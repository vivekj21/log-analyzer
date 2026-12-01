# Try it on a throwaway cluster

Back to the [README](../README.md).

This demo builds a small test cluster on your computer, breaks one application on purpose, and lets Log Analyzer find the cause. It uses the built-in rules, so **nothing leaves your computer and no API key is needed**. When you finish, one command deletes the cluster.

You need Docker, [k3d](https://k3d.io), `kubectl`, `git` and Go (the version named in `go.mod`; see [INSTALL.md](INSTALL.md)). It takes about five minutes.

## 0. Get the program

The demo uses the newest code, so build the program from source. This makes one file, `bin/log-analyzer`:

```bash
git clone https://github.com/vivekj21/log-analyzer
cd log-analyzer
go build -o bin/log-analyzer ./cmd/analyzer
./bin/log-analyzer --version        # prints the version
```

Stay in this folder for the rest of the demo. (After version 0.2.0 is released you can also download the program from the [Releases page](https://github.com/vivekj21/log-analyzer/releases); then write `log-analyzer` where this page says `./bin/log-analyzer`.)

## 1. Make a cluster that you can throw away

```bash
k3d cluster create la-demo --servers 1 --agents 0 --no-lb
kubectl config current-context        # must print k3d-la-demo
```

If the last command prints anything else, stop. Do not run the next steps against a real cluster.

## 2. Start an application that cannot start

```bash
kubectl apply -f - <<'YAML'
apiVersion: v1
kind: Namespace
metadata:
  name: la-demo
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: config-demo
  namespace: la-demo
spec:
  replicas: 1
  selector:
    matchLabels: {app: config-demo}
  template:
    metadata:
      labels: {app: config-demo}
    spec:
      containers:
        - name: app
          image: busybox:1.36
          command: ["sh", "-c", "echo 'FATAL: required setting DATABASE_URL is missing, invalid configuration' >&2; exit 1"]
YAML
sleep 60
kubectl get pods -n la-demo           # STATUS shows CrashLoopBackOff or Error
```

The application prints one error line and stops. Kubernetes keeps restarting it.

## 3. Ask Log Analyzer

```bash
./bin/log-analyzer --llm heuristic --namespace la-demo --service config-demo \
  --symptom "pod in CrashLoopBackOff right after deploy"
```

Add `--dry-run` first if you want to see the `kubectl` commands it would run. They are all read-only.

You should get a report whose answer is a bad configuration (`CRASHLOOP_BAD_CONFIG`). Under "Evidence" it quotes the line the application printed, and the evidence check marks that line as found in the pod logs. If the application had printed nothing, the report would say it cannot tell. That is on purpose.

## 4. Clean up

```bash
k3d cluster delete la-demo
kubectl config get-contexts           # pick your own cluster again with: kubectl config use-context <name>
```

## Next

Add an AI model for harder cases ([MODELS.md](MODELS.md)), and read what leaves your computer in live mode ([DATA-FLOW.md](DATA-FLOW.md)). If a report is wrong, tell us: [SUPPORT.md](SUPPORT.md).
