package observation

import "testing"

func TestMemory(t *testing.T) {
	for line, want := range map[string]string{
		"No evidence of OOMKilled":               "",
		"OOMKilled events were not observed":     "",
		"OOMKilled=0 ENOSPC=0":                   "",
		`{"OOMKilled": 0}`:                       "",
		"Reason: OOMKilled":                      "Reason: OOMKilled",
		"web 0/1 OOMKilled 0 5m":                 "web 0/1 OOMKilled 0 5m",
		"No OOMKilled events; Reason: OOMKilled": "Reason: OOMKilled",
		"OOMKilled=1, OOMKilled=0":               "OOMKilled=1",
		"OOMKilled=0.5":                          "OOMKilled=0.5",
	} {
		if got := Memory(line); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}

func TestInterpret(t *testing.T) {
	for _, tc := range []struct {
		before, signal, after string
		want                  verdict
	}{
		{"", "OOMKilled", " events 0 retries=3", negative},
		{"", "OOMKilled", " events not observed retries=2", negative},
		{"", "OOMKilled", " events since 12:30: 0", ambiguous},
		{"", "OOMKilled", " in 15", ambiguous},
		{"", "OOMKilled", " events in last hour: 0 retries=3", negative},
		{"", "OOMKilled", " events in last 15", ambiguous},
		{"", "OOMKilled", " events in past hour: 2 errors=0", affirmative},
		{"", "panic", ": no such file or directory", affirmative},
		{"", "panic", ": error reading config", affirmative},
		{"", "panic", ": unknown type", affirmative},
		{"No evidence of a ", "CrashLoopBackOff", " state", negative},
		{"without any recent ", "OOMKilled", " events", negative},
		{"never observed ", "DiskPressure", "", negative},
		{"not a ", "panic", ": normal startup", negative},
		{"0 ", "ENOSPC", " errors", negative},
		{"", "DiskPressure", " False 12m", negative},
		{"", "OOMKilled", " events over the past 15 minutes: 0", negative},
		{"", "ENOSPC", " errors within 24h=0.00", negative},
		{"", "CrashLoopBackOff", " count: false", negative},
		{"", "panic", ": false", negative},
		{"", "NullPointerException", " count=0", negative},
		{"", "fatal error", ": none", negative},
		{"", "OOMKilled", "=unknown", ambiguous},
		{"", "DiskPressure", " Unknown", ambiguous},
		{"", "CrashLoopBackOff", "?", ambiguous},
		{"", "OOMKilled", " events in the last 10 minutes", ambiguous},
		{"", "panic", "", ambiguous},
		{"possible ", "ENOSPC", "", ambiguous},
		{"example: ", "OOMKilled", "", ambiguous},
		{"", "OOMKilled", " events in previous 5 minutes: 2", affirmative},
		{"", "panic", ": runtime error: slice bounds out of range", affirmative},
		{"", "fatal error", ": concurrent map writes", affirmative},
		{"", "DiskPressure", " True 5m", affirmative},
		{"worker-1 0/1 ", "CrashLoopBackOff", " 0 2m", affirmative},
		{"java.lang.", "OutOfMemoryError", ": Java heap space", affirmative},
		{"write failed: ", "no space left on device", "", affirmative},
	} {
		if got := interpret(tc.before, tc.signal, tc.after); got != tc.want {
			t.Errorf("%q: got %d, want %d", tc.before+tc.signal+tc.after, got, tc.want)
		}
	}
}

func TestStructuredStatus(t *testing.T) {
	for _, line := range []string{`{"reason":"OOMKilled","exitCode":137}`, "reason=OOMKilled exitCode=137", "Reason: OOMKilled"} {
		if Memory(line) == "" {
			t.Errorf("missed %q", line)
		}
	}
	for _, line := range []string{`{"type":"DiskPressure","status":"False"}`, "DiskPressure: False", "DiskPressure Unknown", "ENOSPC=0"} {
		if Disk(line) {
			t.Errorf("unexpected disk incident for %q", line)
		}
	}
}

func TestMixedObservations(t *testing.T) {
	for _, tc := range []struct {
		line  string
		match func(string) bool
	}{
		{"No evidence of an OOMKilled event; java.lang.OutOfMemoryError: Java heap space", func(s string) bool { return Memory(s) != "" }},
		{"Reason: OOMKilled and no panic: healthy", func(s string) bool { return Memory(s) == "Reason: OOMKilled" }},
		{"No OOMKilled events. Reason: CrashLoopBackOff", CrashLoop},
		{"No panic: normal, panic: runtime error", func(s string) bool { return Panic(s) == "panic: runtime error" }},
		{"panic: index out of range; no panic: healthy", func(s string) bool { return Panic(s) != "" }},
		{"ENOSPC errors in last hour: 0; write: no space left on device", Disk},
		{"DiskPressure=False, DiskPressure=True", Disk},
		{"CrashLoopBackOff=false; Reason: CrashLoopBackOff", CrashLoop},
	} {
		if !tc.match(tc.line) {
			t.Errorf("missed affirmative evidence in %q", tc.line)
		}
	}
}
