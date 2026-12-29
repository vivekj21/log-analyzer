# AI models and API keys

Back to the [README](../README.md). Every setting is in [CONFIG.md](CONFIG.md).

## Use a real AI model

Without a key, built-in rules analyze the log and nothing leaves your computer. With a key, masked log text is also sent to the model service you choose, and the note at the end names it. To keep a run on your computer even with a key set, add `--llm heuristic`.

Use an API key for a hosted provider. Subscription sign-in with OAuth is unsupported. For a custom server, use its final address. The client refuses redirects. Check the [model budgets](CONFIG.md#model-budgets) before sending long logs.

**Your API key.** Best: keep the key in a file only you can read (`chmod 600`) and pass `--api-key-file`. In Kubernetes, use a Secret mounted as a file (the Helm chart does this). An environment variable also works, but it is not recommended for company use: anyone who can dump the environment, for example in a CI log or a debug dump, can read the key. The tool itself never prints the key.

The program [masks recognised secrets and email addresses](DATA-FLOW.md). In log-file mode, if the model service fails, the report still contains the rule-based part, says the model part is missing, and the command exits with an error.

**Which AI model?** You choose; nothing is tied to one company:

```bash
# Gemini (default)
log-analyzer --namespace=production --gemini-key-file="$HOME/.keys/gemini"
# Any OpenAI-compatible service: OpenAI, Groq, OpenRouter, Mistral, or Ollama on your own machine
log-analyzer --namespace=production --provider=openai --base-url=https://api.groq.com/openai/v1 --model=<model name> --api-key-file="$HOME/.keys/groq"
# Claude
log-analyzer --namespace=production --provider=anthropic --model=<model name> --api-key-file="$HOME/.keys/anthropic"
```

Model names change often, so only Gemini has a built-in default. Base addresses must use https (or localhost); see [docs/CONFIG.md](CONFIG.md).
Status: Gemini and Groq (model `openai/gpt-oss-120b`) are tested against the real services; see [accuracy/RESULTS.md](../accuracy/RESULTS.md). The Anthropic client is so far tested only against a local fake server.
