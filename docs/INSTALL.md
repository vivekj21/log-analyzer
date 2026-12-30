# Install

Back to the [README](../README.md).

**Option A: download it (easiest).** Open the [Releases page](https://github.com/vivekj21/log-analyzer/releases), choose the newest version, and download the one file for your computer:

| Your computer | File to download |
|---|---|
| Windows | `log-analyzer_<version>_windows_amd64.zip` |
| Mac with an Apple chip (M1 or newer) | `log-analyzer_<version>_darwin_arm64.tar.gz` |
| Mac with an Intel chip | `log-analyzer_<version>_darwin_amd64.tar.gz` |
| Linux (Intel or AMD) | `log-analyzer_<version>_linux_amd64.tar.gz` |
| Linux (ARM) | `log-analyzer_<version>_linux_arm64.tar.gz` |

Unpack it. You get one program: `log-analyzer` (`log-analyzer.exe` on Windows). Nothing else needs installing. Check that it works: `log-analyzer --version`.

Your computer may warn about a program from an unknown publisher, because these programs are not signed with a paid developer certificate. That is expected. To be sure the file is the real one, [verify the download](#verify-a-download).
- Windows: choose "More info", then "Run anyway".
- Mac: if it says the developer cannot be verified, run `xattr -d com.apple.quarantine ./log-analyzer` once.

**Option B: run it from source.** You need Go 1.21 or newer. The exact Go version the project builds with is written in `go.mod`. If your Go is older, Go downloads that version by itself the first time you run it (this needs internet, and it does not work when `GOTOOLCHAIN=local` is set: then install the version from `go.mod`). Use `go run ./cmd/analyzer` wherever the examples below say `log-analyzer`. Or build one file once, in the folder you cloned: `go build -o bin/log-analyzer ./cmd/analyzer`, and then run `./bin/log-analyzer`.

**Other things you may need later:** `kubectl`, logged in to the cluster, for a live cluster ([CLUSTER.md](CLUSTER.md)). An API key for a real AI model ([MODELS.md](MODELS.md)). `git`, only if you want reports committed to Git ([OUTPUT.md](OUTPUT.md)).

## Verify a download

Each release has a file `checksums.txt` that lists every download with its fingerprint. Three checks, from simple to strong. Do at least the first one.

1. **Is the file complete and unchanged?** Compute the fingerprint and compare it with the line for your file in `checksums.txt`.
   - Linux: `sha256sum <file>`
   - Mac: `shasum -a 256 <file>`
   - Windows (PowerShell): `Get-FileHash .\<file> -Algorithm SHA256`
2. **Did this project publish `checksums.txt`?** It is signed. With [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) installed, download `checksums.txt` and `checksums.txt.sigstore.json` from the same release and run:
   ```bash
   cosign verify-blob --bundle checksums.txt.sigstore.json \
     --certificate-identity-regexp '^https://github.com/vivekj21/log-analyzer/\.github/workflows/release\.yml@refs/tags/v' \
     --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
   ```
   It prints `Verified OK`.
3. **Was it built by this project's release workflow, from a known commit?** With the [GitHub CLI](https://cli.github.com/) installed: `gh attestation verify <file> --repo vivekj21/log-analyzer`.

The image supports local Git reports and kubectl. It has no interactive shell,
shell-based Git hooks or Git network helpers. Use a separate client to push reports.

The container image `ghcr.io/vivekj21/log-analyzer` (Linux, Intel/AMD and ARM) is signed the same way:

```bash
cosign verify ghcr.io/vivekj21/log-analyzer:<version> \
  --certificate-identity-regexp '^https://github.com/vivekj21/log-analyzer/\.github/workflows/release\.yml@refs/tags/v' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Each archive also comes with a software bill of materials (`*.sbom.json`) that lists what is inside.
