# A live cluster

Back to the [README](../README.md).

## Investigate a live Kubernetes cluster

Needs `kubectl`, logged in to that cluster. The tool only reads from the cluster that `kubectl` points to now, and only with read-only commands.

```bash
log-analyzer --api-key-file=/path/to/key --namespace=production --service=payment-service \
  --symptom="HTTP 504 and pods crashing" --since=2h
```

**Which pods will it read?** Use the Kubernetes Service name for `--service`. The investigation lists pods in the namespace for context and uses the Service selector to find the workload. If Kubernetes explicitly says the Service does not exist, it tries the label `app=<name>`. If the Service lookup fails for another reason or there is no usable selector, it withholds pod logs, descriptions and metrics.

**Before you run it**, check `kubectl config current-context`. Node descriptions can include other namespaces and are off by default. [Cluster access](SECURITY.md) requires both `--allow-cluster-reads` and Kubernetes permission.

Add `--dry-run` at the end of the same command to print the `kubectl` commands instead of running them. The report then has no real data, and says so. Everything in [OUTPUT.md](OUTPUT.md) (`--output`, `--git-repo`) works here too.

To see exactly what the analysis worked from, add `--save-tool-output DIR`. It saves the masked output of every tool call, one numbered file each, in a new or empty folder only you can read (for example `01-list_pods.txt`). The files hold real text from your cluster, so treat the folder as sensitive. It works only for a cluster investigation here, not with `--log-file` or `--server`.
