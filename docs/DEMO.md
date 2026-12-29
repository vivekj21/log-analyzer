# Try it on a throwaway cluster

Back to the [README](../README.md).

This demo builds a small test cluster on your computer, breaks one application on purpose, and lets Log Analyzer find the cause. It uses the built-in rules, so **no logs go to an AI service and no API key is needed**. When you finish, one command deletes the cluster.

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
If macOS blocks the download, [verify it](INSTALL.md#verify-a-download) before you continue.

**Stay in this folder for the rest of the demo.** In the commands below, `./log-analyzer` means "the program in this folder".

(You want the newest code instead of the release? Build it from source: [INSTALL.md](INSTALL.md), Option B.)

## 1. Make a cluster that you can throw away

```bash
k3d cluster create la-demo --servers 1 --agents 0 --no-lb
kubectl config current-context        # must print k3d-la-demo
```

If the last command prints anything else, stop. Do not run the next steps against a real cluster.

## 2. Start the test application

This small script checks for a setting called `DATABASE_URL`. We leave it out on purpose. The script uses no real data and never contacts a database.

```bash
kubectl --context k3d-la-demo apply -f - <<'YAML'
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
          command:
            - sh
            - -c
            - |
              if [ -z "$DATABASE_URL" ]; then
                echo 'FATAL: required setting DATABASE_URL is missing, invalid configuration' >&2
                exit 1
              fi
              exec sleep 3600
YAML
sleep 60
kubectl get pods -n la-demo           # STATUS shows CrashLoopBackOff or Error
```

The application prints one error line and stops. Kubernetes keeps restarting it.

## 3. Ask Log Analyzer

Keep the same terminal and context. This namespace contains only the test application, so the namespace name is enough.

**Step 3.1 (optional). Look first, touch nothing.** A dry run prints the `kubectl` commands the program would run, and runs none of them:

```bash
./log-analyzer --llm heuristic --namespace la-demo \
  --symptom "pod keeps restarting" --dry-run
```

You should see lines that start with `[Executor]`, such as `Tool=list_pods Command=kubectl [get pods ...]`. All of them only read. Then a message that starts with `DRY RUN`, and a report that says `CANNOT_DETERMINE`. That is correct: nothing was read, so there is nothing to find.

**Step 3.2. The real run.** The same command, without `--dry-run`:

```bash
./log-analyzer --llm heuristic --namespace la-demo \
  --symptom "pod keeps restarting"
```

Follow the tool names in the output.

| Tool | What it checks here |
|---|---|
| `list_pods` | Which pod keeps restarting? |
| `get_events` | What did Kubernetes report? |
| `describe_pod` | How did the container stop? |
| `get_pod_logs` | What did the application say before it stopped? |

Look for **`CRASHLOOP_BAD_CONFIG`**. The restart tells you what happened. The quote under **Evidence** tells you which setting to check.

## 4. Verify the cause

Read the previous container's log directly.

```bash
kubectl --context k3d-la-demo logs -n la-demo deployment/config-demo --previous
```

Compare this line with the quote from `get_pod_logs`.

```text
FATAL: required setting DATABASE_URL is missing, invalid configuration
```

If there is no previous container yet, wait for a restart. If the report says `CANNOT_DETERMINE`, check the pod status in step 2 and repeat step 3.2 once the line appears.

**Optional. Test the fix yourself.** These commands change only the demo deployment. Log Analyzer never runs them. Give the script a dummy value and wait for the new pod.

```bash
kubectl --context k3d-la-demo set env -n la-demo deployment/config-demo DATABASE_URL=demo
kubectl --context k3d-la-demo rollout status -n la-demo deployment/config-demo --timeout=90s
kubectl --context k3d-la-demo get pods -n la-demo
```

The new pod should show `1/1` and `Running`. This confirms the script passed its startup check.

## 5. Clean up

```bash
k3d cluster delete la-demo
kubectl config get-contexts           # pick your own cluster again with: kubectl config use-context <name>
```

## Next

Add an AI model for harder cases ([MODELS.md](MODELS.md)), and read what leaves your computer in live mode ([DATA-FLOW.md](DATA-FLOW.md)). If a report is wrong, tell us: [SUPPORT.md](SUPPORT.md).
