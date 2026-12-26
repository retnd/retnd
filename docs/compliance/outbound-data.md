# Everything that connects out, and what it sends

This is the list behind the privacy disclosure's "what does it connect to" and "does any of it leave the NAS" sections. I wrote it from the code (every package that dials, sends mail, opens an SSH session, runs an operator program or serves a download), not from memory. `core/tests/privacygate` holds it: it fails when a Go package outside the tests starts dialling out without a row here, when a row names a package that no longer does, when a Go file gains another means of reaching out, when a web file (the UI, the provider front ends, the Synology page, CSS and HTML included) gains a `fetch`, an address, an `@import` or a library that can dial, when the code uses a `WebSocket`, `EventSource`, `sendBeacon` or the like at all, when a dependency is added that the last section does not classify, and when the privacy pages stop saying the kinds listed here.

The guard works per file, not per package. It sees a call to `net.Dial`, `net.Dialer`, `net.Resolver`, `.DialContext`, `net.Lookup*`, `net.Listen`, `tls.Dial`, `tls.Client`, an `http.Client`, `http.DefaultClient`, `http.DefaultTransport`, `http.Get/Post/Head/PostForm`, `ReverseProxy`, `exec.Command*` and `procseam.Command*` (with the program's name when it is a literal, and `exec:value` when the function is held in a variable), an `exec.Cmd` value, `os.StartProcess`, `syscall.Exec`, `net.DialIP`, `net.ResolveIPAddr` and their kin, `tls.Dialer`, `log/syslog`, `sftp.NewClient`, a dot import of any of those, and an import of a library that can dial (`golang.org/x/crypto/ssh`, `net/smtp`, rclone, kopia, the AWS SDK, the MCP library). Every file that does one of these is a `go` line below, with exactly those means, so a second program or a second library in a file that is already listed turns the test red. A package that reaches the network only through another listed package (the lifecycle engine uploading through the rclone adapter, say) has no row of its own; the package that dials does. What the guard cannot see is what a dependency does inside itself (rclone's S3 and SFTP code, the AWS SDK's own calls, kopia's S3 blob store, the MCP library); the rows for those packages say what retnd asks them to do.

## Go packages

| Id | What | Where (package, then the file that holds the call) | What is sent | When | Packages |
|---|---|---|---|---|---|
| OUT-1 | Retained copies to and from a storage destination (S3 or an S3-speaking endpoint) | `core/internal/transport/rclone` (`adapter.go`, `medium.go`, `localplace.go`) | The copy's bytes (an age file when encryption is on), object keys and sizes, listings, one existence request (HEAD) for the destination key before the first upload of a copy, an `If-None-Match: *` header on the first upload, one object metadata value (`x-amz-meta-retnd-claim`, a random 128-bit hex id drawn per move: not derived from any secret, key, path or person, and kept in the local journal so a later check can tell the object is ours), and the credentials as the request signature; a fixed probe object on a connection check | Backup placement and moves, scrub and restore tests (reads), a medium's connection check | `core/internal/transport/rclone` |
| OUT-2 | An incremental (kopia) repository in a bucket, for the sets that use the incremental engine | `core/internal/backupengine/kopia` (`s3connection.go`) | Kopia's encrypted blobs, bucket and prefix, credentials as the signature | Backup runs and repository maintenance | `core/internal/backupengine/kopia` |
| OUT-3 | Reading a backup source over SFTP (or from a local folder, where the same adapter reads and deletes with no network), and deleting from it | `core/internal/transport/rclone` (`ssh.go`, `sourcestream.go`, `enumerate.go`, and `adapter.go` `DeleteRemote`, called from `core/internal/lifecycle/remotedelete.go`) | Listings and stat requests, a `sha256sum` run on the host, the file bytes read back, and the key that authenticates; and, for an artifact set that is not `read_only` (an incremental set never reaches this call: `TestOnlyTheArtifactPipelineEverDeletesFromASource_1559`), a request that removes the source file after its backup is verified and committed and the file is proved to be the one that was copied | Discovery and ingest; the deletion after each verified backup, never in a set whose resolved `read_only` is true (a set's own setting wins over its source's default) | `core/internal/transport/rclone` |
| OUT-4 | A write check on a source | `core/internal/transport/rclone` (`sourcewriteprobe.go`) | A tiny probe file under the source's remote path, then its deletion | An operator's connection or write check (cached five minutes) | `core/internal/transport/rclone` |
| OUT-5 | Recovery back to the source host, the default of `retnd recover` (target kind `source`) | `core/service` (`recover_run.go`, `recover_source.go`), `core/internal/transport/rclone` (`sourceupload.go`) | The verified recovered file into a new `retnd-recovered-*` folder under the source's path, SFTP only, never over an existing file; for a recovery of several, also a manifest, `manifest-<operation id>.json`, with the operation id, time, set, outcome, target, totals and, per file, the artifact id, name, status, which copy was used, size, SHA-256, file name, and the failure code and message of one that failed (no key ids) | An operator's recovery action | `core/service` |
| OUT-6 | Recovery to a storage destination (target kind `storage`) | `core/service` (`recover_run.go` `uploadRecovered`, `recovermany.go`) | The recovered file and, for several, `recovery-manifest.json` (the same fields as OUT-5's manifest) | An operator's recovery action | `core/service` |
| OUT-7 | Recovery as a browser download (target kind `download`) | `apps/common/webhost` (`handlers_recovery.go`), `apps/common/webhost/serve` (`ui.go`) | The verified recovered bytes, staged on the engine host first, to the signed-in browser session that minted the grant (single use, sixty seconds, session-bound) | An operator's click | `apps/common/webhost/serve` |
| OUT-8 | Recovery into the staging folder (target kind `staging`) | `core/service` (`recover_run.go`) | A local file under the recovery staging root; nothing leaves the host | An operator's recovery action | `core/service` |
| OUT-9 | Alert webhook | `core/internal/alert` (`httpsink.go`) | One JSON request per alert (kind, scope, title, message, time), never a credential or script output; HTTPS unless the operator allowed plain HTTP; no redirects | When an alert fires or refreshes, only with delivery `webhook` and a URL | `core/internal/alert` |
| OUT-10 | Account mail | `apps/common/email` (`email.go`), `apps/common/auth/local` | A verification, password-reset or test message with a one-time link, to the operator's own address through the SMTP host they nominated | An operator's action | `apps/common/email` |
| OUT-11 | Workflow hooks on a remote host | `core/internal/remoteexec` (`client.go`, `run.go`), `core/service` (`workflowpreflight.go`, `workflowengine.go`) | The hook's script and its resolved environment, secrets included, on the SSH session's standard input; the client pins the host key. The host comes from `workflows.exec_connections` and need not be a backup source | Each workflow run with remote steps, plus preflight and health probes | `core/internal/remoteexec`, `core/service` |
| OUT-12 | Connection tests and the host-key probe | `core/internal/sourcecheck`, `core/internal/transport/rclone` (`hostkeyprobe.go`), `core/service` (`connectiontest.go`, `backupsethostkey.go`) | A DNS lookup, a TCP connect and an SSH key exchange with no credentials, to a host the operator typed or configured | A connection test or the wizard's host-key step | `core/internal/sourcecheck` |
| OUT-13 | DNS lookups for redaction | `core/internal/obs` (`redact.go`) | A name lookup of each configured host, to learn which strings to redact; nothing else | Config load and reload | `core/internal/obs` |
| OUT-14 | An operator's own program | `core/internal/secretref`, `core/internal/lifecycle` (`verify.go`, `restorecheck.go`), `core/internal/transport/rclone` (`keysource.go`, `passphrase.go`, `keyencryption.go`) | An argument vector the operator configured (key and secret commands, validators): a path or nothing. What such a program does on the network is the operator's | When the secret is needed, and on verify and restore tests | `core/internal/secretref`, `core/internal/lifecycle` |
| OUT-15 | Validator and restore-check hooks in a local container, and drive health | `core/internal/hostrunner`, `core/internal/drives` (`smartctl`) | A local docker invocation with no network by default; a local `smartctl` read | Verify and restore tests, drive health | `core/internal/hostrunner`, `core/internal/drives` |
| OUT-16 | The command line and the agent server talking to the engine | `core/internal/apiclient`, `core/cmd/retnd` | API calls with the session or token, to `RETND_API_URL` or the local deployment; plain HTTP to a non-loopback address needs an acknowledgement | When the operator runs a verb | `core/internal/apiclient`, `core/cmd/retnd` |
| OUT-17 | The web host proxying to the engine, and its health check | `apps/common/webhost/serve` (`ui.go`), `apps/generic/cmd/retnd-web` (`main.go`) | Every UI request, forwarded to the engine upstream on the compose network; a GET to its own loopback | Each request; the container health check | `apps/common/webhost/serve`, `apps/generic/cmd/retnd-web` |
| OUT-18 | In-process replays and local sockets | `apps/common/webhost` (`agentmcp.go`), `core/agentmcp`, `apps/common/auth/local` (`forwarded.go`), `core/internal/procseam` | Nothing leaves the process: an agent's tool call replayed into the router (the agent server speaks MCP over standard input and output, `core/cmd/retnd/agentserve.go`), a forwarded-header parse, the one wrapper over `exec.Command` | Agent calls | `core/internal/procseam`, `core/agentmcp`, `apps/common/webhost` |
| OUT-19 | Tools that ship in the repository and not in the product | `core/cmd/gotestwatch`, `core/internal/copycrypt/suitetest`, `apps/common/email/emailtest`, `core/internal/testtier` | Nothing in a deployment | Development and tests | `core/cmd/gotestwatch`, `core/internal/copycrypt/suitetest`, `apps/common/email/emailtest` |

Metrics are pulled, not pushed: `GET /metrics` answers a scraper that holds its own credential, and nothing in the code pushes or remote-writes. The sidecar beside a local copy is not uploaded (`recovery.ManifestObjectKey` has no caller outside tests). Searched and not found in non-test Go: update checks, telemetry, analytics, ACME, price or exchange-rate fetches, `ssh.Dial`, `sftp.NewClient`, `exec.Command("ssh"…)`, other mail paths, WebSocket or gRPC imports (the last one by the `net` and `http` patterns above, not by a separate grep).

## The UI

The one API client is `ui/shared/src/api/client.ts` and it sends same-origin requests to `/api/v1`. The only other `fetch` calls are the session probe and the liveness probe, both same-origin. Absolute URLs in the UI sources are links the operator clicks (nothing is fetched), examples, or fixtures:

| Id | File | What it holds |
|---|---|---|
| UI-1 | `ui/shared/src/api/client.ts` | The one `fetch`, to `BASE + path` |
| UI-2 | `ui/shared/src/platform/localSession.ts` | A same-origin session probe |
| UI-3 | `ui/shared/src/utilities/useServiceRecovery.ts` | A same-origin liveness probe |
| UI-4 | `ui/shared/src/assurance/AssuranceSection.tsx` | A link to the recovery documentation |
| UI-5 | `ui/shared/src/components/RecoveryFields.tsx` | Links to two mail-provider help pages, opened on click with `rel="noreferrer"` |
| UI-7 | `ui/shared/src/pages/S3DestinationWizard.tsx` | Endpoint examples in presets |
| UI-9 | `ui/shared/src/components/fieldHelpCopy.ts` | An example URL in help text |
| UI-10 | `ui/shared/src/components/ActivityDock.tsx` | The default origin `http://127.0.0.1:8080` printed in a command the operator copies |
| UI-11 | `ui/shared/src/design-system/icons.tsx` | The SVG namespace |
| UI-12 | `ui/shared/src/components/stepterminal/hostile.ts` | Hostile-input fixtures that prove the sanitiser, never fetched |
| UI-13 | `ui/shared/src/drives/mockDrives.ts`, `ui/shared/src/agents/mockAgents.ts` | Mock data |

The fonts are served from the app's own `/fonts`, the page loads no external script or stylesheet, and the build has no telemetry.

## What the test holds, line by line

The lines below are what `core/tests/privacygate` compares with the tree, in both directions. A `go` line names a Go file outside the tests and everything that makes it able to reach out: a call into `net`, `net/http`, `crypto/tls`, `os`, `syscall` or `os/exec` (`exec:` and the program's name when the first argument is a literal, `exec:?` when it is not), a `.DialContext`, a dot import of one of those, or an import of a library that can dial. A `web` line names a file of the web interface (`ui/shared/src`, `ui/shared/index.html`, every `apps/*/frontend` and the Synology package's page) with its `fetch` calls counted, every absolute or protocol-relative address it names, any CSS `@import`, and the libraries it imports that can dial. A `mod` line and an `npm` line classify every direct dependency of the Go modules and of `ui/shared`, as `dials` (a file importing it is listed by name) or `silent`. A dependency or an import the lines do not classify fails the test, so adding one means reading this section and choosing.

```text
mod filippo.io/age: silent
mod github.com/aws/aws-sdk-go-v2: dials
mod github.com/aws/aws-sdk-go-v2/credentials: dials
mod github.com/aws/aws-sdk-go-v2/service/s3: dials
mod github.com/aws/aws-sdk-go-v2/service/sts: dials
mod github.com/go-chi/chi/v5: silent
mod github.com/google/uuid: silent
mod github.com/klauspost/compress: silent
mod github.com/kopia/kopia: dials
mod github.com/modelcontextprotocol/go-sdk: dials
mod github.com/rclone/rclone: dials
mod golang.org/x/crypto: silent
mod golang.org/x/sys: silent
mod gopkg.in/yaml.v3: silent
mod modernc.org/sqlite: silent
mod mvdan.cc/sh/v3: silent
npm @causlts/core: silent
npm react: silent
npm react-dom: silent
npm react-router-dom: silent
```

What this holds: which files may reach out, by which means, and which dependencies may. What it does not hold, and this page does not claim: what a listed library does inside itself (rclone, the AWS and kopia S3 code, the MCP library), what a program the administrator configures does, which bytes go over a connection the code is allowed to open, a second address in a file that is already listed (the line says the file dials, not where), a call made through reflection or a plugin, and anything outside the Go and web sources of this repository (the container image, the NAS, the packaging scripts).

```text
go apps/common/email/email.go: .DialContext, crypto/tls.Client, imports net/smtp, net.Dialer
go apps/common/email/emailtest/sink.go: net.Listen
go apps/common/webhost/agentmcp.go: imports github.com/modelcontextprotocol/go-sdk
go apps/common/webhost/serve/ui.go: net/http.DefaultTransport, net/http.Transport, net/http/httputil.ReverseProxy
go apps/generic/cmd/retnd-web/main.go: net/http.Client
go core/agentmcp/prompts.go: imports github.com/modelcontextprotocol/go-sdk
go core/agentmcp/resources.go: imports github.com/modelcontextprotocol/go-sdk
go core/agentmcp/server.go: imports github.com/modelcontextprotocol/go-sdk
go core/cmd/gotestwatch/run.go: exec:go
go core/cmd/retnd/agentserve.go: imports github.com/modelcontextprotocol/go-sdk
go core/cmd/retnd/remote.go: net/http.Client, net/http.DefaultTransport, net/http.Transport
go core/internal/alert/httpsink.go: net/http.Client, net/http.DefaultTransport, net/http.Transport
go core/internal/apiclient/client.go: net/http.Client
go core/internal/backupengine/kopia/adapter.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/connectionrecord.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/enginepolicy.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/localrestore.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/repository.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/s3connection.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/stream.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/tree.go: imports github.com/kopia/kopia
go core/internal/backupengine/kopia/verify.go: imports github.com/kopia/kopia
go core/internal/copycrypt/suitetest/suitetest.go: exec:?
go core/internal/drives/source.go: exec:?
go core/internal/hostrunner/client.go: .DialContext, net.Dialer
go core/internal/hostrunner/container.go: exec:?
go core/internal/hostrunner/exec.go: exec:?, os/exec.Cmd
go core/internal/hostrunner/server.go: net.DialTimeout, net.Listen
go core/internal/lifecycle/restorecheck.go: exec:?
go core/internal/lifecycle/verify.go: exec:?
go core/internal/obs/redact.go: net.LookupHost
go core/internal/procseam/procseam.go: exec:?, os/exec.Cmd
go core/internal/remoteexec/client.go: .DialContext, imports golang.org/x/crypto/ssh, net.Dialer
go core/internal/remoteexec/run.go: imports golang.org/x/crypto/ssh
go core/internal/secretref/secretref.go: exec:?
go core/internal/sourcecheck/sourcecheck.go: .DialContext, imports golang.org/x/crypto/ssh, net.DefaultResolver, net.Dialer
go core/internal/transport/rclone/adapter.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/backends.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/errors.go: imports github.com/rclone/rclone, imports golang.org/x/crypto/ssh
go core/internal/transport/rclone/execidentity.go: imports github.com/rclone/rclone, imports golang.org/x/crypto/ssh
go core/internal/transport/rclone/hostkeyprobe.go: .DialContext, imports golang.org/x/crypto/ssh, net.Dialer
go core/internal/transport/rclone/keyencryption.go: exec:?, imports github.com/rclone/rclone
go core/internal/transport/rclone/keysource.go: exec:?, imports golang.org/x/crypto/ssh
go core/internal/transport/rclone/localplace.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/medium.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/mediumcreds.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/mediumrestore.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/passphrase.go: exec:?, imports github.com/rclone/rclone
go core/internal/transport/rclone/progress.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/signalexit.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/sourcestream.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/sourceupload.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/sourcewriteprobe.go: imports github.com/rclone/rclone
go core/internal/transport/rclone/ssh.go: imports github.com/rclone/rclone
go core/service/backupsethostkey.go: imports golang.org/x/crypto/ssh
go core/service/connectiontest.go: imports golang.org/x/crypto/ssh
go core/service/sshkeys.go: imports golang.org/x/crypto/ssh
web ui/shared/src/agents/mockAgents.ts: url:https://example.invalid/ignore-previous-instructions
web ui/shared/src/api/client.ts: fetch×1
web ui/shared/src/assurance/AssuranceSection.tsx: url:https://github.com/retnd/retnd/blob/main/docs/recovery.md#scrubbing-and-recovery-tests-what-runs-on-its-own-and-what-it-costs
web ui/shared/src/components/ActivityDock.tsx: url:http://127.0.0.1:8080
web ui/shared/src/components/RecoveryFields.tsx: url:https://support.google.com/mail/answer/81126, url:https://www.smtp2go.com/
web ui/shared/src/components/fieldHelpCopy.ts: url:http://alertmanager:9093
web ui/shared/src/components/stepterminal/hostile.ts: fetch×1, url:https://evil.example/, url:https://evil.example/steal?t=1, url:https://evil.example/x\u009cpayload
web ui/shared/src/design-system/icons.tsx: url:https://creativecommons.org/licenses/by/4.0/, url:https://fontawesome.com, url:https://fontawesome.com/license/free
web ui/shared/src/drives/mockDrives.ts: url:https://example.com/990pro-datasheet, url:https://example.com/durability, url:https://example.com/prices
web ui/shared/src/pages/S3DestinationWizard.tsx: url:http://minio.internal:9000, url:https://s3.us-west-002.backblazeb2.com, url:https://s3.wasabisys.com
web ui/shared/src/platform/localSession.ts: fetch×1
web ui/shared/src/utilities/useServiceRecovery.ts: fetch×1
```
