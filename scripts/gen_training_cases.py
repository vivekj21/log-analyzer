#!/usr/bin/env python3
"""Writes the training cases for the Laya training experiment (training/README.md explains the experiment).

Every case is one small broken app, in the same file format as accuracy/cases/*.yaml, with a known cause.
The same case file is made the same way every time (nothing is random between runs), so a reviewer can
regenerate the folder and see no difference (make check-training-cases does exactly that).

These are NEW apps. None of them is a copy of an accuracy/cases/ case: the names, numbers, ports, images and
log lines differ. Those 33 cases stay a final exam that Laya never trains on.

Usage: python3 scripts/gen_training_cases.py [--count N] [--out training/cases]
  --count N   variants per style (default 12; at most 14). A style is one way a fault can look, for example "a pod killed for memory".
"""
import argparse
import json
import os
import random
import sys

# App names. None of them is used by an accuracy case (the exam), so a training case never shares a name with it.
APPS = ["billing", "catalog", "checkout", "ledger", "gateway", "scheduler", "uploader", "auditor", "ingest", "profile",
        "pricing", "cart", "tracker", "notifier", "indexer", "thumbnailer", "invoicer", "shipping", "sessions",
        "recommender", "importer", "reviews", "coupons", "loyalty", "webhooks", "fraudcheck", "geocoder", "translator"]


# ---- small helpers that build YAML text -------------------------------------------------------------------------

def ind(text, n):
    return "".join((" " * n + line if line.strip() else line) + "\n" for line in text.splitlines())


def ctr(image, cmd=None, args=None, script=None, extra=""):
    """The lines of one container (left-aligned; dep() indents them)."""
    t = "image: %s\n" % image
    if script is not None:
        t += 'command: ["sh", "-c"]\nargs:\n  - |\n' + ind(script.strip("\n"), 4)
    else:
        if cmd is not None:
            t += "command: %s\n" % json.dumps(cmd)
        if args is not None:
            t += "args: %s\n" % json.dumps(args)
    return t + extra


def dep(app, container, replicas=1, pod_extra=""):
    s = ("apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: %s, namespace: @NS@}\nspec:\n  replicas: %d\n"
         "  selector: {matchLabels: {app: %s}}\n  template:\n    metadata: {labels: {app: %s}}\n    spec:\n"
         % (app, replicas, app, app))
    if pod_extra:
        s += ind(pod_extra, 6)
    return s + "      containers:\n        - name: app\n" + ind(container, 10)


def svc(name, selector_app, port, target):
    return ("apiVersion: v1\nkind: Service\nmetadata: {name: %s, namespace: @NS@}\nspec:\n  selector: {app: %s}\n"
            "  ports: [{port: %s, targetPort: %s}]\n" % (name, selector_app, port, target))


def docs(*parts):
    return "---\n".join(parts)


def server(app):
    """A tiny web server that listens on 8080."""
    return dep(app, ctr("busybox:1.36", script='echo "listening on 8080"\nexec httpd -f -p 8080 -h /tmp'))


def caller(app, host_port_path, verb="GET", seconds=5, what=None):
    url = "http://" + host_port_path
    what = what or "%s %s" % (verb, url)
    script = ('while true; do\n  echo "$(date +%%T) ERROR: %s failed: $(wget -q -T 3 -O- %s 2>&1 | head -c 150)"\n'
              '  sleep %d\ndone\n' % (what, url, seconds))
    return dep(app, ctr("busybox:1.36", script=script))


def loop_echo(app, line, seconds=5, extra="", replicas=1):
    return dep(app, ctr("busybox:1.36", script="while true; do echo '%s'; sleep %d; done\n" % (line, seconds), extra=extra),
               replicas=replicas)


def pick(rng, seq):
    return seq[rng.randrange(len(seq))]


def svc_hdr(rng, app):
    """Sometimes the person names the service, sometimes not (then the whole namespace is looked at)."""
    return app if rng.random() < 0.6 else "-"


# NOTE ON SYMPTOMS. The rule-based collector (internal/llm/heuristic.go) reads a pod's description and logs only when the pod
# looks unhealthy or the text mentions a failure word (crash, error, fail, timeout, latency, slow ...). A fault that is visible
# only in the logs of a healthy-looking pod (database lock, dependency down, wrong name, wrong Service, no permission) would
# otherwise be saved with no logs at all, a training row with no evidence. So every symptom of those styles has such a word.

# ---- the styles. Each returns the pieces of one case; case_text() turns them into the file ------------------------

def s_oom(rng, a, b):
    limit = pick(rng, [30, 40, 50, 64])
    vm = pick(rng, [150, 200, 256, 300])
    body = dep(a, ctr("polinux/stress", cmd=["stress"], args=["--vm", "1", "--vm-bytes", "%dM" % vm, "--vm-hang", "1"],
                      extra="resources:\n  requests: {memory: 20Mi}\n  limits: {memory: %dMi}\n" % limit))
    return dict(expect="OOM_KILLED", symptom=pick(rng, ["pod keeps restarting and being killed", "%s restarts again and again" % a,
                                                        "the pod disappears and comes back every minute"]),
                service=svc_hdr(rng, a), verify="reasons_have %s 'OOMKilled' || exit_code_is %s 137" % (a, a),
                mentions=["(OOM|memory)"], body=body)


def s_oom_exit(rng, a, b):
    """A memory hog that runs as a CHILD of the start script, so only the child is killed and the container ends with
    exit code 137 and the reason "Error": the pod description never says OOMKilled. The cause is the same as in the
    style "oom"; the evidence has another shape."""
    limit = pick(rng, [48, 64, 96, 128])
    hog = pick(rng, ["head -c %d /dev/zero | tail" % (limit * 3 * 1024 * 1024), "cat /dev/zero | tail", "yes | tr -d '\\n' | tail"])
    what = pick(rng, ["the price table", "the product index", "yesterday's orders", "the customer list", "the image cache"])
    script = 'echo "INFO %s starting"\necho "INFO loading %s into memory"\n%s\n' % (a, what, hog)
    body = dep(a, ctr("busybox:1.36", script=script, extra="resources:\n  requests: {memory: 20Mi}\n  limits: {memory: %dMi}\n" % limit))
    return dict(expect="OOM_KILLED", symptom=pick(rng, ["the %s pod restarts every minute" % a, "%s keeps going away and coming back" % a,
                                                        "pod keeps restarting after it loads data"]),
                service=svc_hdr(rng, a), verify="exit_code_is %s 137 && ! reasons_have %s 'OOMKilled'" % (a, a),
                mentions=["(OOM|memory|137)"],
                note="the memory hog is a child of the shell: the container ends with exit code 137 and reason Error, with no OOMKilled in the pod description",
                body=body)


def s_image(rng, a, b):
    host = pick(rng, ["registry.invalid", "images.invalid", "ghcr.invalid", "mirror.invalid"])
    org = pick(rng, ["acme-shop", "platform", "demo-team", "internal"])
    tag = pick(rng, ["1.0", "2.3.1", "v7", "latest", "2024-11"])
    body = dep(a, ctr("%s/%s/%s:%s" % (host, org, a, tag)))
    return dict(expect="IMAGE_PULL_FAIL", symptom=pick(rng, ["pod stuck and never starts", "the new %s pod does not start" % a,
                                                             "the rollout of %s never finishes" % a]),
                service=svc_hdr(rng, a), verify="reasons_have %s 'ImagePullBackOff|ErrImagePull'" % a,
                mentions=[host], body=body)


def s_crash_missing(rng, a, b):
    s = pick(rng, ["DATABASE_URL", "REDIS_HOST", "PAYMENT_ENDPOINT", "QUEUE_NAME", "SMTP_HOST", "JWT_SECRET", "BROKER_ADDR"])
    msg = pick(rng, ["FATAL: required setting %s is missing, invalid configuration" % s,
                     "config error: %s is not set; refusing to start" % s,
                     "panic: cannot load configuration: environment variable %s is empty" % s])
    code = pick(rng, [1, 2, 78])
    body = dep(a, ctr("busybox:1.36", cmd=["sh", "-c", "echo '%s' >&2; exit %d" % (msg, code)]))
    return dict(expect="CRASHLOOP_BAD_CONFIG", symptom=pick(rng, ["pod in CrashLoopBackOff right after deploy",
                                                                  "%s keeps crashing since the last release" % a,
                                                                  "the new version of %s will not stay up" % a]),
                service=svc_hdr(rng, a), verify="logs_have %s '%s' && [ \"$(restarts %s)\" -ge 1 ]" % (a, s, a),
                mentions=[s], body=body)


def s_crash_parse(rng, a, b):
    path = pick(rng, ["/etc/app/config.yaml", "/config/settings.json", "/etc/%s/app.conf" % a])
    n = pick(rng, [4, 9, 12, 27])
    msg = pick(rng, ["FATAL: cannot parse %s: yaml: line %d: did not find expected key" % (path, n),
                     "ERROR: invalid config file %s: unexpected token at line %d, column 3" % (path, n),
                     "fatal: %s: json: cannot unmarshal string into field timeout of type int" % path])
    body = dep(a, ctr("busybox:1.36", cmd=["sh", "-c", "echo '%s' >&2; exit 1" % msg]))
    return dict(expect="CRASHLOOP_BAD_CONFIG", symptom=pick(rng, ["%s crashes on start after a config change" % a,
                                                                  "pod in CrashLoopBackOff after the config update"]),
                service=svc_hdr(rng, a), verify="logs_have %s '%s' && [ \"$(restarts %s)\" -ge 1 ]" % (a, path, a),
                mentions=[path], body=body)


def s_crash_noisy(rng, a, b):
    """The one line that explains the crash is followed by many harmless lines (the last lines of the log say nothing)."""
    s = pick(rng, ["DATABASE_URL", "REDIS_HOST", "SMTP_HOST", "API_TOKEN", "TENANT_ID", "STORAGE_BUCKET"])
    n = pick(rng, [40, 80, 150])
    msg = pick(rng, ["FATAL: required setting %s is missing" % s, "error: %s must be set before the service can start" % s,
                     "panic: configuration invalid: %s is empty" % s])
    script = ('echo "INFO booting %s"\necho "%s"\ni=0\nwhile [ $i -lt %d ]; do echo "INFO releasing resource $i"; i=$((i+1)); done\nexit 1\n'
              % (a, msg, n))
    return dict(expect="CRASHLOOP_BAD_CONFIG", symptom=pick(rng, ["%s keeps crashing after the last release" % a, "%s restarts again and again and fails" % a]),
                service=svc_hdr(rng, a), verify="logs_have %s '%s' && [ \"$(restarts %s)\" -ge 1 ]" % (a, s, a), mentions=[s],
                note="the line that explains the crash comes first; many harmless shutdown lines follow it",
                body=dep(a, ctr("busybox:1.36", script=script)))


def s_dblock(rng, a, b):
    table = pick(rng, ["invoices", "stock_levels", "sessions", "ledger_entries", "carts"])
    txn = rng.randrange(1000, 9999)
    msg = pick(rng, ["ERROR: query failed: Lock wait timeout exceeded; try restarting transaction (table %s, waiting on transaction %d)" % (table, txn),
                     "ERROR: canceling statement due to lock timeout (relation \"%s\", blocked by process %d)" % (table, txn),
                     "WARN: %s row lock held by session %d for 45s; request timed out" % (table, txn)])
    body = loop_echo(a, msg, seconds=3)
    return dict(expect="DB_LOCK", symptom=pick(rng, ["API requests end in timeouts", "%s requests hang and then fail" % a,
                                                     "saving changes in %s fails or takes forever" % a]),
                service=svc_hdr(rng, a), verify="logs_have %s 'Lock wait timeout|lock timeout|row lock'" % a,
                mentions=["(lock|%s)" % table],
                simulated="the app only prints database-lock errors; there is no real database", body=body)


def s_dependency(rng, a, b):
    dep_name, port, what = pick(rng, [("redis", 6379, "cache lookup"), ("memcached", 11211, "cache lookup"),
                                      ("rabbitmq", 5672, "queue publish"), ("search-index", 9200, "index query"),
                                      ("cache-proxy", 6380, "cache lookup")])
    body = docs(dep(dep_name, ctr("busybox:1.36", cmd=["sleep", "3600"]), replicas=0), svc(dep_name, dep_name, port, port),
                caller(a, "%s:%d/" % (dep_name, port), what="%s to http://%s:%d/" % (what, dep_name, port)))
    return dict(expect="DEPENDENCY_DOWN", symptom=pick(rng, ["pages load slowly and some requests fail", "%s fails for some users" % a,
                                                             "%s errors out now and then" % a]),
                service=a, verify="logs_have %s 'refused'" % a,
                mentions=[dep_name, "(no endpoints|0 replicas|zero replicas|scaled|no running pods|no pods|replicas)"],
                simulated="%s is a Deployment scaled to 0 replicas (someone scaled it down); there is no real %s running" % (dep_name, dep_name),
                body=body)


def s_dns(rng, a, b):
    port = pick(rng, [8080, 8000, 3000])
    wrong = a + pick(rng, ["-service", "-svc", "-api"])
    path = pick(rng, ["/charge", "/lookup", "/items", "/validate"])
    parts = [server(a), svc(a, a, port, 8080)]
    if rng.random() < 0.5:
        parts.append(loop_echo(pick(rng, ["stocks", "reviews-cache", "prices"]), "INFO background sync ok"))
    parts.append(caller(b, "%s:%d%s" % (wrong, port, path), verb=pick(rng, ["GET", "POST"])))
    return dict(expect="DNS_FAIL", symptom=pick(rng, ["%s shows errors when it needs %s" % (b, a), "calls from %s fail" % b,
                                                      "the %s page shows errors for customers" % b]),
                service=b, verify="logs_have %s 'bad address'" % b,
                mentions=[wrong, "(DNS|resolve|lookup|bad address|no such host)"], body=docs(*parts))


def s_healthy_plain(rng, a, b):
    line = pick(rng, ["GET /health 200 OK 3ms", "GET /healthz 200 OK 12ms", "GET /status 200 OK 5ms"])
    key = line.split(" OK")[0]
    body = loop_echo(a, line)
    return dict(expect="NO_FAULT", symptom=pick(rng, ["a user said the site felt slow earlier", "someone saw a blip on the dashboard yesterday",
                                                      "the on-call asked whether anything is wrong with %s" % a]),
                service=svc_hdr(rng, a), verify="logs_have %s '%s' && [ \"$(restarts %s)\" = 0 ] && [ \"$(phase %s)\" = Running ]" % (a, key, a, a),
                mentions=["(health|healthy|nothing)"], notclaim=["OOMKilled", "CrashLoopBackOff", "ImagePullBackOff"],
                note="false alarm. The app is fine; the right answer is \"no fault\"", body=body)


def s_healthy_noisy(rng, a, b):
    warn = pick(rng, ["WARN cache miss for key user:4412, falling back to the database",
                      "WARN slow request 850ms GET /search (limit 2000ms)", "WARN retry 1/3 succeeded after 80ms"])
    script = "while true; do\n  echo 'INFO request ok 4ms'\n  echo '%s'\n  sleep 5\ndone\n" % warn
    body = dep(a, ctr("busybox:1.36", script=script))
    return dict(expect="NO_FAULT", symptom=pick(rng, ["the %s logs show warnings and some errors, is something wrong?" % a,
                                                      "a teammate is worried about errors in the %s logs" % a]),
                service=svc_hdr(rng, a), verify="logs_have %s 'WARN' && [ \"$(restarts %s)\" = 0 ] && [ \"$(phase %s)\" = Running ]" % (a, a, a),
                mentions=["(health|healthy|nothing|no fault|normal|running)"], notclaim=["OOMKilled", "CrashLoopBackOff", "ImagePullBackOff"],
                note="false alarm. The warnings are normal and the pod is healthy; the right answer is \"no fault\"", body=body)


def s_liveness(rng, a, b):
    wait = pick(rng, [30, 40, 50])
    f = pick(rng, ["/tmp/ok", "/tmp/started"])
    thing = pick(rng, ["warming caches", "loading the model", "building the index"])
    script = 'echo "starting, %s"\nsleep %d\ntouch %s\necho "ready"\nsleep 3600\n' % (thing, wait, f)
    probe = ("livenessProbe:\n  exec: {command: [\"cat\", \"%s\"]}\n  initialDelaySeconds: 2\n  periodSeconds: 3\n"
             "  failureThreshold: %d\n" % (f, pick(rng, [1, 2])))
    return dict(expect="LIVENESS_PROBE_KILL", symptom=pick(rng, ["the restart count of this pod keeps climbing", "%s restarts every few seconds" % a]),
                service=a, verify="has_event 'Liveness probe failed' && [ \"$(restarts %s)\" -ge 1 ]" % a,
                mentions=["liveness"], body=dep(a, ctr("busybox:1.36", script=script, extra=probe)))


def s_readiness_exec(rng, a, b):
    f = pick(rng, ["/tmp/ready", "/tmp/healthy", "/var/run/ready"])
    probe = "readinessProbe:\n  exec: {command: [\"cat\", \"%s\"]}\n  periodSeconds: 5\n" % f
    body = dep(a, ctr("busybox:1.36", cmd=["sh", "-c", "echo 'app started, listening'; sleep 3600"], extra=probe))
    return dict(expect="READINESS_PROBE_FAIL", symptom=pick(rng, ["service gets no traffic, pod shows 0/1 ready", "%s is Running but not ready" % a]),
                service=svc_hdr(rng, a), verify="[ \"$(phase %s)\" = Running ] && has_event 'Readiness probe failed'" % a,
                mentions=["(readiness|not ready)"], body=body)


def s_readiness_http(rng, a, b):
    path = pick(rng, ["/ready", "/readyz", "/healthz"])
    port = pick(rng, [8080, 9000])
    probe = "readinessProbe:\n  httpGet: {path: %s, port: %d}\n  periodSeconds: 5\n" % (path, port)
    body = dep(a, ctr("busybox:1.36", cmd=["sh", "-c", "echo 'app started'; sleep 3600"], extra=probe))
    return dict(expect="READINESS_PROBE_FAIL", symptom=pick(rng, ["no traffic reaches %s, pod shows 0/1 ready" % a, "the %s pod never becomes ready" % a]),
                service=svc_hdr(rng, a), verify="[ \"$(phase %s)\" = Running ] && has_event 'Readiness probe failed'" % a,
                mentions=["(readiness|not ready)"], body=body)


def s_missing_cm(rng, a, b):
    name = pick(rng, [a + "-settings", "feature-flags", "runtime-config", "tenant-config"])
    extra = "envFrom:\n  - configMapRef: {name: %s}\n" % name
    return dict(expect="MISSING_CONFIG_OBJECT", symptom=pick(rng, ["the %s pod never reaches Running" % a, "%s is stuck after the deploy" % a]),
                service=a, verify="reasons_have %s 'CreateContainerConfigError'" % a, mentions=[name],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra=extra)))


def s_missing_secret(rng, a, b):
    name = pick(rng, ["db-credentials", a + "-api-key", "tls-bundle", "smtp-login"])
    extra = "envFrom:\n  - secretRef: {name: %s}\n" % name
    return dict(expect="MISSING_CONFIG_OBJECT", symptom=pick(rng, ["the %s pod never reaches Running" % a, "%s does not start after the rollout" % a]),
                service=a, verify="reasons_have %s 'CreateContainerConfigError'" % a, mentions=[name],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra=extra)))


def s_missing_key(rng, a, b):
    name = pick(rng, [a + "-env", "shared-config", "limits-config"])
    key = pick(rng, ["LOG_LEVEL", "REGION", "MAX_ITEMS"])
    extra = "env:\n  - name: %s\n    valueFrom:\n      configMapKeyRef: {name: %s, key: %s}\n" % (key, name, key)
    return dict(expect="MISSING_CONFIG_OBJECT", symptom=pick(rng, ["the %s pod never reaches Running" % a, "%s is stuck in a config error" % a]),
                service=a, verify="reasons_have %s 'CreateContainerConfigError'" % a, mentions=[name],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra=extra)))


def s_storage(rng, a, b):
    sc = pick(rng, ["premium-nvme", "gold", "ceph-block", "ssd-retain", "regional-pd"])
    pvc = pick(rng, ["data", "cache", "uploads"])
    size = pick(rng, ["1Gi", "2Gi", "5Gi"])
    claim = ("apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata: {name: %s, namespace: @NS@}\nspec:\n  accessModes: [ReadWriteOnce]\n"
             "  storageClassName: %s\n  resources: {requests: {storage: %s}}\n" % (pvc, sc, size))
    pod_extra = "volumes:\n  - {name: %s, persistentVolumeClaim: {claimName: %s}}\n" % (pvc, pvc)
    body = docs(claim, dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra="volumeMounts: [{name: %s, mountPath: /%s}]\n" % (pvc, pvc)),
                           pod_extra=pod_extra))
    return dict(expect="STORAGE_FAIL", symptom=pick(rng, ["the %s pod never starts" % a, "%s is Pending and nobody knows why" % a]),
                service=a, verify="has_event '%s|unbound'" % sc,
                mentions=["(storage ?class|%s|PersistentVolumeClaim|PVC)" % sc], body=body)


def s_quota_pods(rng, a, b):
    n = pick(rng, [1, 2])
    q = ("apiVersion: v1\nkind: ResourceQuota\nmetadata: {name: pod-cap, namespace: @NS@}\nspec:\n  hard: {pods: \"%d\"}\n" % n)
    body = docs(q, loop_echo(a, "INFO %s processing queue" % a, replicas=n + 2))
    return dict(expect="QUOTA_EXCEEDED", symptom=pick(rng, ["only %d of %d replicas is running after scaling up" % (n, n + 2),
                                                            "scaling %s up did not add all the pods" % a]),
                service=a, verify="has_event 'exceeded quota'", mentions=["quota"], body=body)


def s_quota_cpu(rng, a, b):
    hr, hl = pick(rng, [("100m", "200m"), ("200m", "400m")])
    pr, pl = pick(rng, [("300m", "500m"), ("500m", "800m")])
    q = ("apiVersion: v1\nkind: ResourceQuota\nmetadata: {name: compute-cap, namespace: @NS@}\nspec:\n  hard: {requests.cpu: %s, limits.cpu: %s}\n" % (hr, hl))
    body = docs(q, loop_echo(a, "INFO %s working" % a, replicas=2, extra="resources:\n  requests: {cpu: %s}\n  limits: {cpu: %s}\n" % (pr, pl)))
    return dict(expect="QUOTA_EXCEEDED", symptom=pick(rng, ["the deployment has no pods at all", "%s has zero pods after the deploy" % a]),
                service=a, verify="has_event 'exceeded quota'", mentions=["quota", "cpu"], body=body)


def s_quota_memory(rng, a, b):
    q = ("apiVersion: v1\nkind: ResourceQuota\nmetadata: {name: mem-cap, namespace: @NS@}\nspec:\n  hard: {requests.memory: 64Mi, limits.memory: 128Mi}\n")
    body = docs(q, loop_echo(a, "INFO %s working" % a, replicas=2, extra="resources:\n  requests: {memory: 128Mi}\n  limits: {memory: 256Mi}\n"))
    return dict(expect="QUOTA_EXCEEDED", symptom=pick(rng, ["no %s pods are created" % a, "the deployment shows 0/2 and no pods"]),
                service=a, verify="has_event 'exceeded quota'", mentions=["quota", "memory"], body=body)


RBAC_SCRIPT = r"""SA=/var/run/secrets/kubernetes.io/serviceaccount
while true; do
  echo "$(date +%T) ERROR: reading @RES@ failed: $(curl -s --cacert $SA/ca.crt -H "Authorization: Bearer $(cat $SA/token)" https://kubernetes.default.svc/api/v1/namespaces/$(cat $SA/namespace)/@RES@ | tr '\n' ' ' | tr -s ' ' | cut -c1-400)"
  sleep 10
done
"""


def s_rbac(rng, a, b):
    res = pick(rng, ["secrets", "services", "endpoints", "persistentvolumeclaims", "serviceaccounts", "configmaps"])
    sa = a + "-sa"
    sa_yaml = "apiVersion: v1\nkind: ServiceAccount\nmetadata: {name: %s, namespace: @NS@}\n" % sa
    role = ("apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata: {name: pods-reader, namespace: @NS@}\nrules:\n"
            "  - {apiGroups: [\"\"], resources: [pods], verbs: [get, list]}\n")
    rb = ("apiVersion: rbac.authorization.k8s.io/v1\nkind: RoleBinding\nmetadata: {name: pods-reader, namespace: @NS@}\nsubjects:\n"
          "  - {kind: ServiceAccount, name: %s, namespace: @NS@}\nroleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: pods-reader}\n" % sa)
    d = dep(a, ctr("curlimages/curl:8.10.1", script=RBAC_SCRIPT.replace("@RES@", res)), pod_extra="serviceAccountName: %s\n" % sa)
    return dict(expect="RBAC_DENIED", symptom=pick(rng, ["the %s job keeps failing" % a, "%s fails to read what it needs" % a]),
                service=a, verify="logs_have %s 'forbidden'" % a,
                mentions=["(forbidden|RBAC|Role|permission)", res], body=docs(sa_yaml, role, rb, d))


def s_misroute_selector(rng, a, b):
    port = pick(rng, [8080, 8000])
    body = docs(server(a), svc(a, a + "-api", port, 8080), caller(b, "%s:%d/%s" % (a, port, pick(rng, ["items", "stock", "list"]))))
    return dict(expect="SERVICE_MISROUTE", symptom=pick(rng, ["%s fails to load data from %s" % (b, a), "the %s page is empty and shows errors" % b]),
                service=b, verify="logs_have %s 'refused|can.t connect' && [ -z \"$(k get endpoints %s -o jsonpath='{.subsets}')\" ]" % (b, a),
                mentions=["(selector|endpoints|label)"], body=body)


def s_misroute_port(rng, a, b):
    port = pick(rng, [80, 8000])
    target = pick(rng, [9090, 3000, 8081])
    host = a if port == 80 else "%s:%d" % (a, port)
    body = docs(server(a), svc(a, a, port, target), caller(b, host + "/"))
    return dict(expect="SERVICE_MISROUTE", symptom=pick(rng, ["%s gets connection errors when it talks to %s" % (b, a), "%s fails to reach %s" % (b, a)]),
                service=b, verify="logs_have %s 'refused|can.t connect' && logs_have %s 'listening on 8080'" % (b, a),
                mentions=["(%d|targetPort|port)" % target], body=body)


def s_unsched_cpu(rng, a, b):
    cpu = pick(rng, ["64", "96", "128"])
    return dict(expect="UNSCHEDULABLE", symptom=pick(rng, ["the new pod has been Pending for a long time", "%s never gets a node" % a]),
                service=a, verify="has_event 'FailedScheduling'", mentions=["(cpu|Insufficient|schedul)"],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra="resources:\n  requests: {cpu: \"%s\"}\n" % cpu)))


def s_unsched_mem(rng, a, b):
    mem = pick(rng, ["256Gi", "512Gi", "1Ti"])
    return dict(expect="UNSCHEDULABLE", symptom=pick(rng, ["%s is Pending and does not start" % a, "the pod waits forever for a place to run"]),
                service=a, verify="has_event 'FailedScheduling'", mentions=["(memory|Insufficient|schedul)"],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"], extra="resources:\n  requests: {memory: %s}\n" % mem)))


def s_unsched_selector(rng, a, b):
    key, val = pick(rng, [("disktype", "nvme-x"), ("tier", "gpu-a100"), ("zone", "mars-1")])
    return dict(expect="UNSCHEDULABLE", symptom=pick(rng, ["%s has been Pending since the deploy" % a, "the %s pod is not placed on any node" % a]),
                service=a, verify="has_event 'FailedScheduling'", mentions=["(selector|affinity|label|schedul)"],
                body=dep(a, ctr("busybox:1.36", cmd=["sleep", "3600"]), pod_extra="nodeSelector: {%s: %s}\n" % (key, val)))


def s_silent_exit(rng, a, b):
    wait = pick(rng, [20, 30, 40])
    code = pick(rng, [1, 2, 3, 255])
    return dict(expect="CANNOT_DETERMINE", symptom=pick(rng, ["the %s pod restarts every minute or so" % a, "%s keeps restarting and there is nothing in the logs" % a]),
                service=a, verify="[ \"$(restarts %s)\" -ge 1 ]" % a,
                mentions=["(exit code|no logs|empty|restart|cannot|not enough|nothing)"], notclaim=["OOMKilled"],
                note="the app exits with code %d and prints nothing: the cause cannot be known from the cluster" % code,
                body=dep(a, ctr("busybox:1.36", script="sleep %d\nexit %d\n" % (wait, code))))


def s_silent_started(rng, a, b):
    wait = pick(rng, [20, 30, 40])
    code = pick(rng, [1, 2, 3])
    return dict(expect="CANNOT_DETERMINE", symptom=pick(rng, ["%s restarts every minute, the logs look normal" % a, "the %s pod keeps being restarted" % a]),
                service=a, verify="[ \"$(restarts %s)\" -ge 1 ]" % a,
                mentions=["(exit code|no error|nothing|restart|cannot|not enough)"], notclaim=["OOMKilled"],
                note="the app prints one harmless start line and then exits with code %d: the cause cannot be known from the cluster" % code,
                body=dep(a, ctr("busybox:1.36", script='echo "INFO starting %s"\nsleep %d\nexit %d\n' % (a, wait, code))))


# (style id, function, needs two app names). The style id becomes part of the case name: t-<id>-NN
STYLES = [
    ("oom", s_oom), ("image", s_image), ("crash-missing", s_crash_missing), ("crash-parse", s_crash_parse), ("crash-noisy", s_crash_noisy),
    ("dblock", s_dblock), ("dependency", s_dependency), ("dns", s_dns),
    ("healthy-plain", s_healthy_plain), ("healthy-noisy", s_healthy_noisy),
    ("liveness", s_liveness), ("readiness-exec", s_readiness_exec), ("readiness-http", s_readiness_http),
    ("missing-cm", s_missing_cm), ("missing-secret", s_missing_secret), ("missing-key", s_missing_key),
    ("storage", s_storage), ("quota-pods", s_quota_pods), ("quota-cpu", s_quota_cpu), ("quota-memory", s_quota_memory),
    ("rbac", s_rbac), ("misroute-selector", s_misroute_selector), ("misroute-port", s_misroute_port),
    ("unsched-cpu", s_unsched_cpu), ("unsched-memory", s_unsched_mem), ("unsched-selector", s_unsched_selector),
    ("silent-exit", s_silent_exit), ("silent-started", s_silent_started),
    ("oom-exit", s_oom_exit),     # added last: the styles above, and their evidence, stay exactly as they were
]


def case_text(name, c):
    h = ["# expect: %s" % c["expect"], "# symptom: %s" % c["symptom"], "# set: train", "# service: %s" % c["service"],
         "# verify: %s" % c["verify"]]
    h += ["# must-mention: %s" % m for m in c["mentions"]]
    h += ["# must-not-claim: %s" % m for m in c.get("notclaim", [])]
    if c.get("simulated"):
        h.append("# simulated: %s" % c["simulated"])
    if c.get("note"):
        h.append("# note: %s" % c["note"])
    text = "\n".join(h) + "\n" + c["body"].replace("@NS@", "la-acc-" + name)
    if "@" in text:
        sys.exit("internal error: an unfilled placeholder in %s" % name)
    return text


# Styles with fewer variants than the others (variants 1..N are written, the rest are not).
# oom-exit: the container ends with exit code 137 and the reason "Error" only when kubelet misses the kernel's OOM event,
# a race. Variants 1-9 showed that shape; variants 10-12 came out as OOMKilled twice in a row, so the check
# "no OOMKilled word" refused them. Only what was really collected in the intended shape is kept.
MAX_VARIANTS = {"oom-exit": 9}


def generate(count):
    out = {}
    for sid, fn in STYLES:
        base = random.Random("apps:" + sid).sample(APPS, 8)             # variants 1-4: never changes, evidence already collected
        rest = [x for x in APPS if x not in base]
        extra = random.Random("apps2:" + sid).sample(rest, 2 * (count - 4)) if count > 4 else []
        pool = (base + extra)[:2 * count]
        for i in range(min(count, MAX_VARIANTS.get(sid, count))):
            rng = random.Random("%s:%d" % (sid, i))
            name = "t-%s-%02d" % (sid, i + 1)
            out[name] = case_text(name, fn(rng, pool[2 * i], pool[2 * i + 1]))
    return out


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--count", type=int, default=12, help="variants per style (default 12; variants 1-8 never change)")
    p.add_argument("--out", default="training/cases", help="folder to write (its old *.yaml files are removed first)")
    a = p.parse_args()
    if a.count < 1 or a.count > 14:
        sys.exit("--count must be between 1 and 14")
    cases = generate(a.count)
    os.makedirs(a.out, exist_ok=True)
    for f in os.listdir(a.out):
        if f.endswith(".yaml"):
            os.remove(os.path.join(a.out, f))
    for name, text in cases.items():
        with open(os.path.join(a.out, name + ".yaml"), "w") as fh:
            fh.write(text)
    per = {}
    for text in cases.values():
        e = text.split("\n", 1)[0].replace("# expect: ", "")
        per[e] = per.get(e, 0) + 1
    print("wrote %d cases to %s" % (len(cases), a.out))
    for e in sorted(per):
        print("  %-24s %d" % (e, per[e]))


if __name__ == "__main__":
    main()
