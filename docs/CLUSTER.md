# A live cluster

Back to the [README](../README.md).

## Investigate a live Kubernetes cluster

Needs `kubectl`, logged in to that cluster. The tool only reads from the cluster that `kubectl` points to now, and only with read-only commands.

```bash
log-analyzer --api-key-file=/path/to/key --namespace=production --service=payment-service \
  --symptom="HTTP 504 and pods crashing" --since=2h
```

Add `--dry-run` at the end of the same command to print the `kubectl` commands instead of running them. The report then has no real data, and says so. Everything in [OUTPUT.md](OUTPUT.md) (`--output`, `--git-repo`) works here too.
