# Inside Kubernetes (Helm)

Back to the [README](../README.md). The `make` commands run from a clone of the repository.

## Run it inside Kubernetes


```bash
make docker-build            # push the image to a registry your cluster can reach
kubectl create secret generic gemini-key --from-literal=GEMINI_API_KEY="your-key"
helm install inv1 deploy/helm/log-analyzer --set gemini.existingSecret=gemini-key \
  --set llm.mode=live --set llm.acknowledgeDataLeavesCluster=true \
  --set investigation.namespace=production --set investigation.service=payment-service
kubectl logs -f job/inv1
```

The Job prints the report to its log (`kubectl logs`) and also commits it to a Git repository inside the pod at `/data/incidents`.

In live mode the chart mounts your Secret as a read-only file, not as an environment variable. The chart's default is `llm.mode=heuristic`: nothing leaves the cluster, but it is less accurate. Live mode sends masked log text to Gemini and needs the `acknowledgeDataLeavesCluster` switch. See [docs/DATA-FLOW.md](DATA-FLOW.md).

**Always on, as a web service.** Instead of a one-off Job, the chart can run `log-analyzer serve` in your cluster. List the namespaces it may read:

```bash
helm install la deploy/helm/log-analyzer --set server.enabled=true --set 'server.namespaces={shop,payments}'
kubectl get secret la-token -o jsonpath='{.data.token}' | base64 -d > token
kubectl port-forward svc/la 8080:8080 &
log-analyzer --server 127.0.0.1:8080 --token-file token --namespace shop
```

The chart makes a random token (a Secret, mounted as a file) and keeps it when you upgrade. To use your own, create a Secret with the key `token` and set `server.tokenSecret`. The service uses the same read-only account as the Job, with one Role in each listed namespace. It speaks plain http: putting TLS in front of it is your ingress's job. Reports are kept in memory for one hour and are lost when the pod restarts. Model settings (`llm.*`) are the same as for the Job. Chat and ratings are `server.notifySecret`, `server.publicUrl` and `server.ratings.enabled` (see [docs/CHATOPS.md](CHATOPS.md) and [docs/RATINGS.md](RATINGS.md)). See [docs/API.md](API.md) for the calls.

## Read permissions

By default the Job reads only `investigation.namespace` and the server reads only
`server.namespaces`. Those namespaces must exist. ConfigMap access is off by default.

**Upgrade note.** Setting `rbac.clusterWide=true` permits namespaced reads across the
cluster. It no longer grants node access. To allow node descriptions with chart-managed
RBAC, explicitly set both `rbac.clusterWide=true` and `policy.allowClusterReads=true`.
This adds `get` on nodes and passes `--allow-cluster-reads` to the Job or server.
The description can include workloads from other namespaces. Keep this disabled when
serving clients that should only see their own namespace.

With `rbac.create=false`, manage Kubernetes permissions separately. The analyzer still
requires `policy.allowClusterReads=true` for node access. Neither setting enables the
sensitive ConfigMap tool.

**Try it free on a throwaway local cluster** (needs Docker and k3d; no API key, it uses the built-in rule-based model via `--llm heuristic`):

```bash
make k3d-e2e     # waits up to 5 minutes for all 3 faults, then checks each diagnosis
make helm-k3d    # builds the image, installs the Helm chart, checks the result
```

Both create their own cluster and delete it afterwards. To run the chart with real Gemini instead (uses a little of your free quota): `GEMINI_API_KEY=... make helm-k3d-live`.

## Your own masking rules

The built-in masking does not know your customer names or order numbers. Add rules for them in a text file, one per line (the format is in [DATA-FLOW.md](DATA-FLOW.md), "Your own masking rules"):

```
text: Acme Payments Ltd
regex: \bCUST-[0-9]{6}\b
```

Give the file to the chart:

```bash
helm upgrade --install la deploy/helm/log-analyzer --set-file masking.rules=mask.txt   # plus your other settings
```

The rules are kept in a Secret (a rule can be a customer name), mounted read-only, and passed to the program with `--mask-file`, for the one-off Job and for the web service. Or make the Secret yourself with the key `rules` and set `masking.existingSecret=<name>`. Use one of the two, not both. A bad rule file stops the pod with a message that names the line and never repeats the rule: read it with `kubectl logs`.
