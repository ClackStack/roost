# Roost

Roost gives AI tools search and read access to your internal documents, without
those documents leaving your network.

Point it at a folder of Word, Excel, PowerPoint, PDF, and text files. It keeps an
index up to date and serves it over [MCP](https://modelcontextprotocol.io) and
REST, with per-token access control and an audit log.

- **No outbound calls by default.** No telemetry, update checks, or model
  downloads. This is [tested against the real binary](SECURITY.md#no-outbound-calls).
- **One static binary.** No runtime, database server, or cgo.
- **Built for several users.** Each token sees only the collections it was
  granted, and every access is logged.
- **Citations.** Results name the page, slide, sheet, or heading they came from.
- **Handles hostile files.** Parsers run in isolated, limited child processes.

## Quick start

Install the latest release (Linux amd64/arm64; re-run to upgrade):

```sh
curl -fsSL https://roost.clackstack.dev/install.sh | sh
```

The script verifies everything against the release's SHA256SUMS first. If roost
is already installed as a `.deb` or `.rpm` package, re-running updates it with
that same package format (never silently falling back to the binary). On fresh
installs with root or sudo on an apt/dpkg or dnf/yum/zypper system it installs
the `.deb` or `.rpm` package (which also installs the hardened systemd unit and
the starter `/etc/roost/roost.toml`); otherwise it installs the self-contained
binary to `/usr/local/bin` (or `~/.local/bin`). Pin a version with
`| sh -s -- v1.2.3`, or force a path with `| sh -s -- --pkg archive` (or
`deb`/`rpm`).

For a server that starts on boot, follow the [Linux service guide](deploy/services.md)
after installing. Configure your collections before starting the service.

Or build from source:

```sh
task build                             # needs Go 1.26+ and Task
./roost setup                          # interactive wizard (or ./roost init)

./roost serve
```

Save the token: it is shown only once. Then try a search:

```sh
curl -H "Authorization: Bearer $TOKEN" -d '{"query":"acquisition timeline"}' \
  http://127.0.0.1:8484/v1/search
```

## Connecting a client

**MCP over HTTP** suits shared servers. For example, in Claude Code:

```sh
claude mcp add --transport http roost https://roost.internal:8484/mcp \
  --header "Authorization: Bearer $TOKEN"
```

**MCP over stdio** suits a client on the same machine as the index:

```json
{
  "mcpServers": {
    "roost": {
      "command": "/usr/local/bin/roost",
      "args": ["mcp", "--config", "/etc/roost/roost.toml"],
      "env": { "ROOST_TOKEN": "roost_..." }
    }
  }
}
```

**REST** suits RAG pipelines, scripts, and frameworks without MCP. The spec is at
`/openapi.json`, and the same token, access rules, and audit log apply.

Already running a web server? The [reverse-proxy deployment guide](deploy/reverse-proxy.md)
shows how to serve MCP and REST under `/roost/` alongside your existing services.

### MCP tools

All tools are read-only.

| Tool | Purpose |
|---|---|
| `list_collections` | Collections you can read |
| `search_documents` | Ranked snippets, with filters for collection, type, path, and date |
| `list_documents` | Browse files, including ones whose text is unavailable and why |
| `get_document_info` | Metadata and an outline of sections |
| `read_document` | Text of a whole document or one section, in pages |

### REST API

| Route | Purpose |
|---|---|
| `POST /v1/search` | Search |
| `GET /v1/collections` | List collections |
| `GET /v1/documents` | List documents |
| `GET /v1/documents/{id}` | Metadata and outline |
| `GET /v1/documents/{id}/text` | Read text |
| `GET /v1/documents/{id}/file` | Download the original |

## Supported files

| Format | What is indexed |
|---|---|
| `.docx` `.docm` | Body, tables, footnotes, comments, headers and footers |
| `.xlsx` `.xlsm` | All sheets, including hidden ones (labelled) |
| `.pptx` `.pptm` | Slides, tables, speaker notes |
| `.pdf` | Text by page |
| `.eml` | Headers and body; attachments are listed but not read |
| `.html` `.htm` `.md` `.txt` `.csv` `.tsv` `.rst` `.log` | Text |

Roost never drops a file silently. Run `roost status` to see anything it could
not fully index:

| Status | Meaning |
|---|---|
| `no_text` | No extractable text, typically a scanned PDF. There is no OCR yet |
| `unsupported` | A format Roost cannot read, such as legacy `.doc`, `.xls`, or `.ppt` |
| `encrypted` | Password protected |
| `too_large` | Over `index.max_file_mb` |
| `failed` | Corrupt, or the parser crashed or timed out |
| `(truncated)` | More text than `index.max_text_mb`; the start was kept |

The default extraction timeout is 5 minutes per file. Upgrades keep any
explicit setting, such as `"2m"` in an existing config. For large documents on
a slow server, set `extract_timeout = "10m"` under `[index]` and restart Roost.
To retry a file that already timed out, rename it within its collection and let
Roost rescan. Changing only the file's timestamp won't trigger extraction.

## Search

Search uses BM25 with stemming, so "acquisition" finds "acquisitions". Use
`"double quotes"` for a phrase and `term*` for a prefix. If no passage contains
every word, Roost falls back to matching any of them, and says so in `mode`.

Keyword search misses a document that says the same thing in other words. To
cover that, you can [enable semantic search](roost.example.toml) through an
embeddings service on your own network, such as Ollama, vLLM, or TEI. Results
from both methods are merged. If the service goes down, search carries on with
keywords and reports it in `warning`.

Enabling this sends document text to that service. See
[SECURITY.md](SECURITY.md#if-you-enable-embeddings).

## Commands

```
roost init                     Write a starter roost.toml
roost setup [--wizard]         Interactive TUI setup wizard and configurator
roost explore                  Interactive TUI to search and inspect indexed docs
roost serve                    Index documents and serve MCP and REST
roost mcp                      Serve MCP over stdio (needs ROOST_TOKEN)
roost index [--prune]          Run one indexing pass, then exit
roost status                   Show coverage and problem files
roost audit [-n N]             Show recent access log entries
roost token create             --name NAME --collections a,b|--all [--ttl 720h]
roost token list
roost token revoke ID
```

Flags go before positional arguments, as in `roost token revoke --config x.toml ID`.

Commands that load configuration (including `setup` and `explore`) use the
first of: `--config PATH`, `$ROOST_CONFIG`, `./roost.toml`, then
`/etc/roost/roost.toml`. An unreadable or invalid config does not fall back to
another file. `roost init` writes `./roost.toml` unless you specify a path with
`--config` or `$ROOST_CONFIG`.

`roost setup` shows the selected config path, collections, and settings in the
configurator. `roost setup --wizard` prefills the guided steps from the same file.
Setup needs access to both the config and its index. For initial package setup,
follow the [Linux service guide](deploy/services.md) so the database is created
by the `roost` account. Saves keep the system config's owner, group, and
permissions so the service can still read it. Local config saves use mode `0600`.

## Deploying

- **Binaries & packages:** `task release` cross-compiles for Linux (amd64 and arm64)
  and builds `.deb` and `.rpm` packages; pushing a `v*` git tag publishes them
  to GitHub Releases after CI runs `task test`, `task race`, and `task e2e`
  against the tagged commit.
- **Linux services:** [Start Roost now and at boot](deploy/services.md) with the
  hardened systemd unit or the OpenRC service for distributions such as Alpine.
- **Container:** see the `Dockerfile`. The image holds only the binary.
- **Air-gapped builds:** `task offline-bundle` packages the source with every
  dependency.

Rescans are the source of truth, so files on NFS and SMB shares are picked up even
though file watching does not work there. If a share unmounts, Roost keeps the
index rather than treating every file as deleted. If a collection really is empty
now, confirm with `roost index --prune`.

## Performance

Measured on a 6-core i5-9400F, with a synthetic corpus of 50,000 text files
(391 MB, 300,000 chunks):

| Measure | Result |
|---|---|
| Full index | 1m58s, 46 MB peak for the server process |
| Index size | 652 MB, about 1.7× the text |
| Search, rare term | 21 ms median |
| Search, two terms | 21 ms median, 146 ms p95 |
| Search, six-word question | 320 ms median, 880 ms p95 |
| Search, a term in nearly every chunk | 710 ms median, 1 s p95 |
| Vector scan, 200,000 × 768 dimensions | 30 ms, excluding the embedding call |

Latency grows with the number of matching chunks, so expect worst-case queries to
slow down in proportion on larger collections. Real Office and PDF files take
longer to index than plain text. Semantic search holds vectors in memory, at about
3 KB per chunk for 768 dimensions.

## Limitations

- No OCR, so scanned PDFs are not searchable.
- No legacy `.doc`, `.xls`, or `.ppt`. Convert them first.
- Email attachments are not extracted.
- Access control is per collection and does not read file system permissions.
- Single node: no clustering or high availability.
- No SSO yet: authentication is by API token.
- PDF extraction was compared with `pdftotext` on 12 technical manuals: median
  99.7% of its vocabulary recovered, worst case 97.5%. Heavily designed layouts,
  right-to-left text, and vertical text have not been evaluated.

## Developing

```sh
task test          # unit tests
task race          # with the race detector
task e2e           # real binary under strace; needs strace, curl, openssl, python3
task fuzz          # fuzz the extractors
task packages      # build .deb and .rpm packages into dist/
task package-test  # test .deb and .rpm lifecycle in Debian/Ubuntu/Fedora/Rocky containers
```

`scripts/gen-fixtures.sh` regenerates test documents with LibreOffice.

## License

[Apache-2.0](LICENSE)
