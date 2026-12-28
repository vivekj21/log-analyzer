package serve

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s-log-analyzer/internal/agent"
	"k8s-log-analyzer/internal/notify"
	"k8s-log-analyzer/internal/rating"
	"k8s-log-analyzer/internal/report"
)

// A report can be rated for this long after it finished, even when the full report has already
// been dropped from memory (finished reports are kept only for Config.ResultTTL).
const (
	rateTTL     = 7 * 24 * time.Hour
	maxRateable = 2000
)

// rateMeta is what is remembered about a finished report so that it can be rated later. It holds
// no log lines: the summary is the model's own short answer.
type rateMeta struct {
	category, confidence, check, summary string
	keyHash                              [32]byte
	hasKey                               bool
	at                                   time.Time
}

var (
	errRatingsOff     = errors.New("ratings are not turned on")
	errUnknownReport  = errors.New("unknown or expired report")
	errNothingToRate  = errors.New("this investigation has no report to rate")
	errBadRatingValue = errors.New("rating must be right, partly or wrong")
)

func newKey() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("no randomness: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// remember keeps what is needed to rate a finished report. It returns the report's rating key, or
// "" when ratings are off or there is no public address to put in a link.
func (s *Server) remember(id string, rep *report.Report) string {
	if s.cfg.Ratings == nil || rep == nil {
		return ""
	}
	m := &rateMeta{category: rep.Category, confidence: rep.Confidence, check: rep.EvidenceCheck.Result,
		summary: cleanText(rep.Summary, 400), at: s.now()}
	key := ""
	if s.cfg.PublicURL != "" {
		key = newKey()
		m.keyHash, m.hasKey = sha256.Sum256([]byte(key)), true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, o := range s.rateable {
		if s.now().Sub(o.at) > rateTTL {
			delete(s.rateable, k)
		}
	}
	for len(s.rateable) >= maxRateable { // drop the oldest
		oldest, at := "", time.Time{}
		for k, o := range s.rateable {
			if oldest == "" || o.at.Before(at) {
				oldest, at = k, o.at
			}
		}
		delete(s.rateable, oldest)
	}
	s.rateable[id] = m
	return key
}

func (s *Server) rateMetaFor(id string) *rateMeta {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.rateable[id]
	if m != nil && s.now().Sub(m.at) > rateTTL {
		delete(s.rateable, id)
		return nil
	}
	return m
}

// recordRating writes one rating line. It is the only place that does, so the API, the terminal
// command and the web page cannot disagree.
func (s *Server) recordRating(id, value, note, via string) error {
	if s.cfg.Ratings == nil {
		return errRatingsOff
	}
	if !rating.Valid(value) {
		return errBadRatingValue
	}
	m := s.rateMetaFor(id)
	if m == nil {
		if j := s.lookup(id); j != nil {
			if st, _, _, _ := j.state(); st != agent.StatusDone && st != agent.StatusPartial {
				return errNothingToRate
			}
		}
		return errUnknownReport
	}
	model := s.cfg.ModelName
	if model == "" {
		model = s.cfg.Mode
	}
	err := s.cfg.Ratings.Add(rating.Entry{ID: id, Category: m.category, Confidence: strings.ToLower(m.confidence),
		EvidenceCheck: m.check, Model: model, Version: s.cfg.Version, Rating: value, Note: note})
	if err != nil {
		log.Printf("[Serve] cannot write the rating: %v", err)
		return err
	}
	log.Printf("[Serve] report %s rated %s (%s)", id, value, via)
	return nil
}

// ---- the API call: POST /v1/investigations/{id}/rating ----

func (s *Server) handleRateAPI(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in struct {
		Rating string `json:"rating"`
		Note   string `json:"note"`
	}
	if err := dec.Decode(&in); err != nil {
		apiError(w, http.StatusBadRequest, "the request is not valid", `send JSON like {"rating":"right"} (right, partly or wrong), with an optional "note"`)
		return
	}
	id := r.PathValue("id")
	switch err := s.recordRating(id, in.Rating, in.Note, "api"); {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "rating": in.Rating, "recorded": true})
	case errors.Is(err, errRatingsOff):
		apiError(w, http.StatusServiceUnavailable, "ratings are not turned on on this server", "start the server with --ratings-file FILE")
	case errors.Is(err, errBadRatingValue):
		apiError(w, http.StatusBadRequest, err.Error(), `send JSON like {"rating":"right"}`)
	case errors.Is(err, errNothingToRate):
		apiError(w, http.StatusConflict, err.Error(), "only investigations that finished with a report can be rated")
	case errors.Is(err, errUnknownReport):
		apiError(w, http.StatusNotFound, "unknown or expired report id",
			fmt.Sprintf("reports can be rated for %d days after they finish, and the list is lost when the server restarts", int(rateTTL/(24*time.Hour))))
	default:
		apiError(w, http.StatusInternalServerError, "the rating could not be saved", "see the server log")
	}
}

// ---- the page people reach from a Slack link: /rate/{id} ----

const pageHead = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Rate this report</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:34rem;margin:2rem auto;padding:0 1rem;color:#1c1c1c}
.box{background:#f4f4f4;border-radius:8px;padding:.8rem 1rem}.ok{background:#e6f4ea;border-radius:8px;padding:.6rem 1rem}
label{display:block;margin:.3rem 0}textarea{width:100%;box-sizing:border-box}button{font-size:1rem;padding:.5rem 1.2rem;margin-top:.6rem}</style></head><body>`

func pageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer") // the key is in the address
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
}

func writePage(w http.ResponseWriter, code int, body string) {
	pageHeaders(w)
	w.WriteHeader(code)
	io.WriteString(w, pageHead+body+"</body></html>")
}

func gone(w http.ResponseWriter) {
	writePage(w, http.StatusNotFound, `<h1>This link does not work</h1><p>The rating link is not valid, or the report is too old, or the server was restarted. Nothing was recorded.</p>`)
}

// metaForKey returns the report's details when the key is the right one for it. A wrong key and an
// unknown report look the same, so the page does not tell anyone which ids exist.
func (s *Server) metaForKey(id, key string) *rateMeta {
	m := s.rateMetaFor(id)
	if m == nil || !m.hasKey || key == "" {
		return nil
	}
	h := sha256.Sum256([]byte(key))
	if subtle.ConstantTimeCompare(h[:], m.keyHash[:]) != 1 {
		return nil
	}
	return m
}

var words = map[string]string{rating.Right: "Right", rating.Partly: "Partly right", rating.Wrong: "Wrong"}

func (s *Server) ratePage(w http.ResponseWriter, id, key string, m *rateMeta, preselect, saved, problem string) {
	var b strings.Builder
	b.WriteString("<h1>Was this report right?</h1>")
	if saved != "" {
		fmt.Fprintf(&b, `<p class="ok">Saved: you rated this report <b>%s</b>. Thank you. You can change your answer below.</p>`, words[saved])
	}
	if problem != "" {
		fmt.Fprintf(&b, `<p class="ok" style="background:#fdecea">%s</p>`, html.EscapeString(problem))
	}
	conf := ""
	if m.confidence != "" {
		conf = ", confidence: " + html.EscapeString(strings.ToLower(m.confidence))
	}
	fmt.Fprintf(&b, `<div class="box"><b>%s</b>%s<br>%s</div>`, html.EscapeString(m.category), conf, html.EscapeString(m.summary))
	if preselect == "" {
		preselect = saved
	}
	fmt.Fprintf(&b, `<form method="post" action="/rate/%s"><input type="hidden" name="k" value="%s"><p>`, html.EscapeString(id), html.EscapeString(key))
	for _, v := range []string{rating.Right, rating.Partly, rating.Wrong} {
		chk := ""
		if v == preselect {
			chk = " checked"
		}
		fmt.Fprintf(&b, `<label><input type="radio" name="r" value="%s" required%s> %s</label>`, v, chk, words[v])
	}
	fmt.Fprintf(&b, `</p><p><label>Note (optional, up to %d characters)<textarea name="note" rows="3" maxlength="%d"></textarea></label></p><button type="submit">Confirm</button></form>`, rating.MaxNote, rating.MaxNote)
	writePage(w, http.StatusOK, b.String())
}

// handleRatePage shows the page. Opening it records nothing: chat tools open links on their own to
// make previews, so only the Confirm button counts.
func (s *Server) handleRatePage(w http.ResponseWriter, r *http.Request) {
	id, key := r.PathValue("id"), r.URL.Query().Get("k")
	m := s.metaForKey(id, key)
	if m == nil || s.cfg.Ratings == nil {
		gone(w)
		return
	}
	pre, saved := r.URL.Query().Get("r"), r.URL.Query().Get("saved")
	if !rating.Valid(pre) {
		pre = ""
	}
	if !rating.Valid(saved) {
		saved = ""
	}
	s.ratePage(w, id, key, m, pre, saved, "")
}

func (s *Server) handleRateSubmit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		writePage(w, http.StatusBadRequest, `<h1>That did not work</h1><p>The form was too large or not valid. Nothing was recorded.</p>`)
		return
	}
	id, key := r.PathValue("id"), r.PostForm.Get("k")
	m := s.metaForKey(id, key)
	if m == nil || s.cfg.Ratings == nil {
		gone(w)
		return
	}
	value := r.PostForm.Get("r")
	if !rating.Valid(value) {
		s.ratePage(w, id, key, m, "", "", "Choose Right, Partly right or Wrong, then press Confirm. Nothing was recorded.")
		return
	}
	if err := s.recordRating(id, value, r.PostForm.Get("note"), "page"); err != nil {
		writePage(w, http.StatusInternalServerError, `<h1>Not saved</h1><p>The rating could not be written. Please tell the person who runs this service.</p>`)
		return
	}
	http.Redirect(w, r, "/rate/"+url.PathEscape(id)+"?k="+url.QueryEscape(key)+"&saved="+value, http.StatusSeeOther)
}

// ---- telling people (ChatOps) ----

func (s *Server) rateLinks(id, key string) *notify.Links {
	if key == "" || s.cfg.PublicURL == "" {
		return nil
	}
	base := s.cfg.PublicURL + "/rate/" + url.PathEscape(id) + "?k=" + url.QueryEscape(key) + "&r="
	return &notify.Links{Right: base + rating.Right, Partly: base + rating.Partly, Wrong: base + rating.Wrong}
}

// announce posts one finished investigation to the chat tool. It runs on its own, after the
// investigation is over, so a slow or broken chat tool can never hold up the next investigation.
func (s *Server) announce(j *job, res *agent.Result, status, errMsg, key string) {
	if s.cfg.Notifier == nil {
		return
	}
	m := notify.Message{ID: j.id, Status: status, Namespace: j.req.Namespace, Service: j.req.Service}
	if status == agent.StatusDone || status == agent.StatusPartial {
		if res == nil || res.Report == nil {
			return
		}
		rep := res.Report
		m.Category, m.Confidence, m.Summary, m.NextCommand = rep.Category, rep.Confidence, rep.Summary, rep.NextCommand
		if len(rep.Recommendations) > 0 {
			m.FirstStep = rep.Recommendations[0]
		}
		m.CheckResult, m.Quoted, m.Verified = rep.EvidenceCheck.Result, rep.EvidenceCheck.Quoted, rep.EvidenceCheck.Verified
		m.DiagnosticSupport = rep.DiagnosticSupport.Result
		m.Links = s.rateLinks(j.id, key)
		m.RateCommand = s.cfg.Ratings != nil && m.Links == nil
	} else {
		m.Error = errMsg
		if m.Error == "" {
			m.Error = status
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.cfg.Notifier.Post(ctx, s.cfg.Notifier.Body(m)); err != nil {
		log.Printf("[Serve] cannot post investigation %s to the chat tool: %v", j.id, err)
		return
	}
	log.Printf("[Serve] investigation %s posted to %s", j.id, s.cfg.Notifier.Host())
}
