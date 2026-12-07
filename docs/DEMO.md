# Try it on a throwaway cluster

Back to the [README](../README.md).

This demo builds a small test cluster on your computer, breaks one application on purpose, and lets Log Analyzer find the cause. It uses the built-in rules, so **nothing leaves your computer and no API key is needed**. When you finish, one command deletes the cluster.

You need Docker, [k3d](https://k3d.io), `kubectl`, `curl` and `tar`. No programming tools. It takes about five minutes.

## 0. Get the program (one download, nothing to install)

Do these steps in order. Each box is one thing to paste into a terminal. On Windows, open WSL (Ubuntu) and do the same.

**Step 0.1. Make an empty folder and go into it.**

```bash
mkdir -p ~/log-analyzer-demo && cd ~/log-analyzer-demo
```

**Step 0.2. Say which computer you have.** Paste only ONE of these four lines.

```bash
OS_ARCH=linux_amd64      # Linux or Windows WSL, Intel or AMD chip (most computers)
OS_ARCH=linux_arm64      # Linux, ARM chip
OS_ARCH=darwin_arm64     # Mac with an Apple chip (M1 or newer)
OS_ARCH=darwin_amd64     # Mac with an Intel chip
```

**Step 0.3. Download the newest version.** This finds the file on the [Releases page](https://github.com/vivekj21/log-analyzer/releases) and downloads it. You can also download it by hand from that page; the file name is `log-analyzer_<version>_<your computer>.tar.gz`.

```bash
TAG=$(curl -sIL -o /dev/null -w '%{url_effective}' https://github.com/vivekj21/log-analyzer/releases/latest | sed 's|.*/tag/||')
curl -L -O "https://github.com/vivekj21/log-analyzer/releases/download/$TAG/log-analyzer_${TAG#v}_${OS_ARCH}.tar.gz"
ls
```

You should see one file, `log-analyzer_<version>_<your computer>.tar.gz`. If `ls` shows nothing, the download failed: open the Releases page in your browser and download the file by hand into this folder.

**Step 0.4. Unpack it and check that it runs.**

```bash
tar xzf log-analyzer_*.tar.gz
./log-analyzer --version
```

You should see a line that starts with `log-analyzer v` and a version number. Now there is a program called `log-analyzer` in this folder.
A Mac may say the program cannot be verified. Run this once and try again: `xattr -d com.apple.quarantine ./log-analyzer`

**Stay in this folder for the rest of the demo.** Every command below starts with `./log-analyzer`, which means "the program in this folder".

(You want the newest code instead of the release? Build it from source: [INSTALL.md](INSTALL.md), Option B.)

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

**Step 3.1 (optional). Look first, touch nothing.** A dry run prints the `kubectl` commands the program would run, and runs none of them:

```bash
./log-analyzer --llm heuristic --namespace la-demo --service config-demo \
  --symptom "pod in CrashLoopBackOff right after deploy" --dry-run
```

You should see lines that start with `[Executor]`, such as `Tool=list_pods Command=kubectl [get pods ...]`. All of them only read. Then a message that starts with `DRY RUN`, and a report that says `CANNOT_DETERMINE`. That is correct: nothing was read, so there is nothing to find.

**Step 3.2. The real run.** The same command, without `--dry-run`:

```bash
./log-analyzer --llm heuristic --namespace la-demo --service config-demo \
  --symptom "pod in CrashLoopBackOff right after deploy"
```

You should get a report whose answer is a bad configuration (`CRASHLOOP_BAD_CONFIG`). Under "Evidence" it quotes the line the application printed, and the evidence check marks that line as found in the pod logs. If the application had printed nothing, the report would say it cannot tell. That is on purpose.

If the report says `CANNOT_DETERMINE` here, wait 30 seconds and run step 3.2 again, then check step 2: `kubectl get pods -n la-demo` must show `CrashLoopBackOff` or `Error`.

## 4. Clean up

```bash
k3d cluster delete la-demo
kubectl config get-contexts           # pick your own cluster again with: kubectl config use-context <name>
```

## Next

Add an AI model for harder cases ([MODELS.md](MODELS.md)), and read what leaves your computer in live mode ([DATA-FLOW.md](DATA-FLOW.md)). If a report is wrong, tell us: [SUPPORT.md](SUPPORT.md).
