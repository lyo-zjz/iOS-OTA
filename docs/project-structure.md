---
name: Project Structure
revision: 1.0.0
revised_at: 2026-11-30
status: authoritative
source_revision: d3e04264808247ec93c84ef0c03df3679cd7ae1f
analysis_model: gpt-6.2-sol
reasoning_effort: xhigh
---

# iOS OTA — Project structure

Enable operators to install and verify Xcode-signed iOS apps, capture screenshots, run native XCTest, sample diagnostics, and control system location through one authenticated macOS bridge to a paired iPhone.

## Boundaries

- Xcode builds and signs apps and test runners. iOS OTA consumes those products; it does not make the phone a native remote Xcode Run Destination.
- Each unprivileged macOS daemon owns one configured iPhone and its verified Apple RemotePairing session. Tailscale supplies reachability, not pairing or app-management authority.
- The Macs and iPhone may be on different physical networks but must be online in the same Tailnet. The bridge must first become active while iOS exposes RemotePairing.
- Device-operation CLI commands use a profile-scoped, owner-only Unix socket. The optional Tailnet HTTPS endpoint is limited to location control with a device-scoped credential.
- Remote capture and testing use Apple developer services on the verified device, not local usbmuxd, WebDriverAgent, or a persistent phone-control server. Native energy traces remain a Performance Trace or Instruments workflow.
- Chicago Garage repos storage publishes binaries and receipts. The two Macs run and are paired independently; publication does not own either pairing or tunnel.

## Modules and components

### Operator workflow and local control

Owns setup guidance, profile selection, local command dispatch, and bridge status observation. [operator-control](../project.catalog.json#L11). [README.md](../README.md).

#### Setup and Xcode handoff

Guides the operator from pairing and bridge activation to installation of Xcode's signed output. Distinguishes installation readback from launch or UI validation. [operator-guide](../project.catalog.json#L21). [README.md](../README.md).

Gate coverage · [operator-workflow-and-access (2)](../project.catalog.json#L399)

#### Bridge profile configuration

Binds daemon startup and client requests to the selected profile, configured phone, and corresponding local socket. [bridge-profile](../project.catalog.json#L31). [config.go](../internal/linkcore/config.go).

Gate coverage · [operator-workflow-and-access (1)](../project.catalog.json#L423)

#### Owner-only local command interface

Carries device-operation requests from short-lived clients to the daemon without transferring ownership of the device session. [owner-socket](../project.catalog.json#L41). [control.go](../internal/linkcore/control.go).

Gate coverage · [operator-workflow-and-access (1)](../project.catalog.json#L435)

#### Profile-scoped status observation

Observes the selected daemon's status without treating reachability or configuration as proof of an active verified session. [bridge-status](../project.catalog.json#L51). [watch.go](../internal/linkcore/watch.go).

Gate coverage · [operator-workflow-and-access (1)](../project.catalog.json#L447)

### Authenticated iPhone bridge

Owns the verified RemotePairing control connection, TLS-PSK data connection, userspace RSD topology, and device-operation admission for one phone. [paired-bridge](../project.catalog.json#L61). [architecture.md](architecture.md).

#### Apple pairing identity and activation

Verifies the configured phone through Apple RemotePairing and keeps the two Macs' pairing identities independent. [pairing-identity](../project.catalog.json#L71). [architecture.md](architecture.md).

Gate coverage · [verified-paired-session (2)](../project.catalog.json#L467)

#### Tailnet reachability and roaming

Uses Tailscale unicast to reach the phone across physical networks. Roaming an active bridge does not imply that a new bridge can activate when RemotePairing is unavailable. [tailnet-reachability](../project.catalog.json#L81). [README.md](../README.md).

Gate coverage · [verified-paired-session (1)](../project.catalog.json#L515)

#### Userspace data tunnel and verified device discovery

Provides the TLS-PSK data path and authenticated RSD device entry. Owns the tunnel's bounded outbound queue and TCP SACK configuration. [tunnel-rsd](../project.catalog.json#L91). [architecture.md](architecture.md).

Gate coverage · [verified-paired-session (2)](../project.catalog.json#L491) · [tunnel-transfer-bounds (2)](../project.catalog.json#L535)

#### Device-operation admission

Serializes app lifecycle requests and makes screenshot contention explicit rather than silently competing for a busy device. [device-operation-admission](../project.catalog.json#L101). [architecture.md](architecture.md).

Gate coverage · [exact-app-lifecycle (1)](../project.catalog.json#L615) · [original-screenshot-output (1)](../project.catalog.json#L755)

### Signed app lifecycle and installed identity

Validates signed app input, mediates install and removal through the paired daemon, and reads back the exact identity reported by the phone. [app-lifecycle](../project.catalog.json#L111). [architecture.md](architecture.md).

#### Signed app input contract

Validates the supplied app and derives the bundle identifier, version, and build used for installation verification. [signed-app-input](../project.catalog.json#L121). [app.go](../internal/linkcore/app.go).

Gate coverage · [exact-app-lifecycle (2)](../project.catalog.json#L567)

#### Paired install and removal

Targets app changes at the daemon's verified device. Installation success requires matching phone-side identity, not merely a successful transfer. [verified-app-mutations](../project.catalog.json#L131). [architecture.md](architecture.md).

Gate coverage · [exact-app-lifecycle (2)](../project.catalog.json#L591)

#### Exact installed-app query

Returns metadata for the requested app only and distinguishes confirmed absence from service failure. [app-readback](../project.catalog.json#L141). [README.md](../README.md).

Gate coverage · [exact-app-lifecycle (3)](../project.catalog.json#L627)

### Remote screenshot capture

Fetches an original full-device PNG through the verified bridge and exports it to a new local file. [remote-screenshot](../project.catalog.json#L151). [remote-capture.md](remote-capture.md).

#### Bounded screenshot service call

Uses the verified device's Instruments channel with a screenshot RPC deadline. Failure is confined to the inner service. [screenshot-service](../project.catalog.json#L161). [remote-capture.md](remote-capture.md).

Gate coverage · [original-screenshot-output (2)](../project.catalog.json#L731)

#### Screenshot socket framing and size limits

Carries one JSON header and an exact-length PNG body over the owner socket. Preserves bytes already read into the client's buffer and enforces payload bounds. [screenshot-framing](../project.catalog.json#L171). [remote-capture.md](remote-capture.md).

Gate coverage · [original-screenshot-output (2)](../project.catalog.json#L683)

#### Original PNG file export

Validates the received PNG and writes its original bytes to a new owner-only file without replacing an existing file. [screenshot-file](../project.catalog.json#L181). [screenshot.go](../cmd/lyo-nodus-ios-ota/screenshot.go).

Gate coverage · [original-screenshot-output (3)](../project.catalog.json#L671)

### Remote native XCTest

Runs signed XCTest products against the verified phone and returns native test results and artifacts. [native-xctest](../project.catalog.json#L191). [remote-capture.md](remote-capture.md).

#### Verified Apple test services

Uses testmanagerd, CoreDevice appservice, and openstdio on the verified RSD device. Developer service discovery after image mounting remains on that device. [xctest-platform](../project.catalog.json#L201). [remote-capture.md](remote-capture.md).

Gate coverage · [native-test-targeting (2)](../project.catalog.json#L775)

#### Bundle, method, and unit-test selection

Maps whole-bundle, selected-method, skipped-method, and native unit-test requests to execution on the paired phone. [xctest-selection](../project.catalog.json#L211). [xctest.go](../cmd/lyo-nodus-ios-ota/xctest.go).

Gate coverage · [native-test-targeting (4)](../project.catalog.json#L799)

#### Xcode-generated test plan input

Reads targets, environment, and selections from an `.xctestrun` file. The referenced signed test products must already be installed. [xctestrun-plan](../project.catalog.json#L221). [README.md](../README.md).

Gate coverage · [native-test-targeting (2)](../project.catalog.json#L847)

#### Native XCTest interaction

Produces tap and swipe events inside the signed XCTest runner, not through a general-purpose remote input interface. [xctest-input](../project.catalog.json#L231). [remote-capture.md](remote-capture.md).

Gate coverage · [native-test-observations (1)](../project.catalog.json#L879)

#### Test reports and artifacts

Returns JUnit XML alongside JSON results, logs, and attachments from the same run. [xctest-results](../project.catalog.json#L241). [README.md](../README.md).

Gate coverage · [native-test-observations (1)](../project.catalog.json#L891)

### Remote developer diagnostics sampling

Collects process and device observations through the verified bridge and reports what was actually observed during the requested interval. [device-sampling](../project.catalog.json#L251). [architecture.md](architecture.md).

#### Target process CPU and memory

Resolves an app to a PID and samples only that PID on the same Instruments connection. Accounts for CPU warm-up, missing rows, and iOS 27 Sysmontap setup. [process-observations](../project.catalog.json#L261). [architecture.md](architecture.md).

Gate coverage · [sampling-measurement-fidelity (5)](../project.catalog.json#L911)

#### Device metrics and app state notifications

Keeps FPS and network observations device-scoped and reports the app identified by each app state notification. [device-event-observations](../project.catalog.json#L271). [README.md](../README.md).

Gate coverage · [sampling-measurement-fidelity (2)](../project.catalog.json#L971)

#### Sampling stream and coverage

Exports bounded newline-delimited JSON with observation counts, coverage, elapsed time, and dropped-message count. Exposes interruptions instead of implying full coverage. [sampling-stream](../project.catalog.json#L281). [architecture.md](architecture.md).

Gate coverage · [sampling-stream-and-lifetime (3)](../project.catalog.json#L1003)

#### Sampling connection ownership

Applies the setup timeout to negotiation only and holds the inner service for the requested interval. Client disconnect releases that service, not the outer bridge. [sampling-connection](../project.catalog.json#L291). [architecture.md](architecture.md).

Gate coverage · [sampling-stream-and-lifetime (2)](../project.catalog.json#L1039)

### Paired phone system location

Controls system location on the verified phone, with daemon-owned location lifetime and an explicitly configured Tailnet entry point. [system-location](../project.catalog.json#L301). [architecture.md](architecture.md).

#### Device-scoped location operation

Applies the requested location to the daemon's verified phone; it does not select a device from caller-supplied network reachability. [location-control](../project.catalog.json#L311). [location.go](../internal/linkcore/location.go).

Gate coverage · [location-effect-and-authority (1)](../project.catalog.json#L1071)

#### Location renewal and persistence

Owns renewal and persistent location behavior independently of the lifetime of a short-lived requester. [location-lifetime](../project.catalog.json#L321). [architecture.md](architecture.md).

Gate coverage · [location-effect-and-authority (2)](../project.catalog.json#L1083)

#### Location-only Tailnet HTTPS interface

Listens on the host Tailnet address only when configured and authenticates a device-scoped credential. Does not expose app management, file reads, or arbitrary developer services. [tailnet-location-endpoint](../project.catalog.json#L331). [architecture.md](architecture.md).

Gate coverage · [location-effect-and-authority (3)](../project.catalog.json#L1107)

### Build, publication, and macOS service delivery

Owns source provenance, build and test entry points, release artifact handoff, and installation as an unprivileged macOS service. [release-delivery](../project.catalog.json#L341). [architecture.md](architecture.md).

#### Pinned Link Core dependency and notices

Defines the exact upstream go-ios revision, repository-owned downstream patch, and third-party attribution for the derived code. [linkcore-provenance](../project.catalog.json#L351). [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md).

Gate coverage · [source-and-build-verification (2)](../project.catalog.json#L1151)

#### Build identity and repository tests

Produces an identifiable release binary and provides repository test evidence distinct from on-device behavior. [build-verification](../project.catalog.json#L361). [build.sh](../scripts/build.sh).

Gate coverage · [source-and-build-verification (2)](../project.catalog.json#L1175)

#### Chicago Garage artifact handoff

Uses Garage repos storage as the publication point for binaries and receipts delivered to the two Macs. Pairing and tunnel ownership stay on the Macs. [garage-publication](../project.catalog.json#L371). [README.md](../README.md).

Gate coverage · [macos-release-handoff (2)](../project.catalog.json#L1207)

#### Unprivileged macOS service installation

Installs Lyo Nodus iOS OTA as a launchd-managed user service without making release storage a runtime dependency for pairing. [macos-service-install](../project.catalog.json#L381). [install.sh](../scripts/install.sh).

Gate coverage · [macos-release-handoff (1)](../project.catalog.json#L1231)

## Gates and atomic acceptance conditions

### Operator setup and owner-only access

Solution · 5 atoms · [`operator-workflow-and-access`](../project.catalog.json#L393)

The setup guide leads to the intended profile, and device commands and status observations use that profile's owner-only interface.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Setup and Xcode handoff | [Setup separates bridge activation from Xcode build and signing](../project.catalog.json#L399) | Follow the guide from pairing and bridge activation to installation of a signed `.app`; no step requires the phone to appear as a remote Xcode Run Destination. [README.md](../README.md) |
| Setup and Xcode handoff | [Readback guidance does not promise launch or UI validation](../project.catalog.json#L411) | Confirm the guide describes `app-read` as installed identity evidence only and directs the operator to a separate workflow for native tests. [README.md](../README.md) |
| Bridge profile configuration | [Profile selection determines the local command target](../project.catalog.json#L423) | Select two distinct profiles and verify that each client resolves its corresponding socket; a request for one profile must not be routed to the other daemon. [profile.example.json](../config/profile.example.json) |
| Owner-only local command interface | [Device commands require access to the owner's Unix socket](../project.catalog.json#L435) | Send a command through the selected profile as the owner, then verify that another local account cannot connect to that socket. [architecture.md](architecture.md) |
| Profile-scoped status observation | [Watch reports activation from the selected daemon](../project.catalog.json#L447) | Observe the selected profile before and after its session becomes verified. Any `active` observation must come from that profile's daemon, not merely from the phone being reachable. [watch.go](../internal/linkcore/watch.go) |

### Verified device session and cross-network operation

Execution · 5 atoms · [`verified-paired-session`](../project.catalog.json#L461)

Cold activation requires Apple verification, the paired data path identifies the configured device, and that active bridge remains usable when the phone changes physical networks.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Apple pairing identity and activation | [Cold activation requires an exposed and verified RemotePairing service](../project.catalog.json#L467) | Start without a warm session. Tailnet reachability alone must not yield `active`; verify activation after the configured phone exposes RemotePairing and passes authentication. [README.md](../README.md) |
| Apple pairing identity and activation | [The two Macs have distinct Apple pairings](../project.catalog.json#L479) | Confirm the MacBook pairing is shown as iOS OTA and the independently paired Mac mini entry as iOS OTA Mac Mini, with neither Mac using the other's pairing identity. [README.md](../README.md) |
| Userspace data tunnel and verified device discovery | [The daemon maintains one authenticated data path for one phone](../project.catalog.json#L491) | Observe one verified control connection, one TLS-PSK data connection, and one userspace RSD topology for the active profile. [architecture.md](architecture.md) |
| Userspace data tunnel and verified device discovery | [Device identity and OS version come from authenticated RSD](../project.catalog.json#L503) | Compare the `DeviceEntry` used for installation and developer services and confirm that its device OS version came from the authenticated RSD handshake. [remote-capture.md](remote-capture.md) |
| Tailnet reachability and roaming | [An active bridge serves requests after the phone roams](../project.catalog.json#L515) | Activate the bridge while RemotePairing is exposed, move the phone from Wi-Fi to cellular with both peers still online in the same Tailnet, and complete an app read through the existing bridge. [README.md](../README.md) |

### Userspace bulk-transfer bounds

Review · 2 atoms · [`tunnel-transfer-bounds`](../project.catalog.json#L529)

The transport has the documented bounded queue and TCP loss-recovery configuration without making a throughput guarantee for other networks.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Userspace data tunnel and verified device discovery | [The userspace outbound queue is capped at 16,384 packets](../project.catalog.json#L535) | Inspect the effective queue capacity and exercise saturation; queued packets must not grow beyond 16,384. [architecture.md](architecture.md) |
| Userspace data tunnel and verified device discovery | [TCP selective acknowledgements are enabled in the userspace tunnel](../project.catalog.json#L547) | Inspect effective TCP settings or a connection negotiation on the userspace path and confirm that SACK is enabled there. [architecture.md](architecture.md) |

### Signed app changes and exact installed identity

Execution · 8 atoms · [`exact-app-lifecycle`](../project.catalog.json#L561)

Only valid signed inputs are accepted for installation, lifecycle operations use the paired device, and readback distinguishes identity, absence, and failure.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Signed app input contract | [Install rejects an unsigned app input](../project.catalog.json#L567) | Submit an unsigned `.app` and verify that it fails validation rather than being reported as installed. [README.md](../README.md) |
| Signed app input contract | [Install input supplies a valid bundle identifier, version, and build](../project.catalog.json#L579) | Exercise app metadata fixtures with valid, missing, and malformed identity values; verify that only valid identity triples are accepted for comparison. [app_test.go](../internal/linkcore/app_test.go) |
| Paired install and removal | [Install success requires exact identity agreement](../project.catalog.json#L591) | Compare the signed input with phone-side readback. Matching bundle identifier, version, and build permits success; a mismatch in any one field must not. [README.md](../README.md) |
| Paired install and removal | [App removal targets the verified phone and requested app](../project.catalog.json#L603) | Request removal through the owner socket and verify that the daemon addresses that app on its configured phone, not another Tailnet device. [architecture.md](architecture.md) |
| Device-operation admission | [App lifecycle requests do not execute concurrently on the device](../project.catalog.json#L615) | Submit overlapping app lifecycle requests for one profile and observe that their device-side work is serialized. [architecture.md](architecture.md) |
| Exact installed-app query | [App read returns only the requested app's metadata](../project.catalog.json#L627) | Query an installed bundle identifier on a phone with multiple apps and verify that the response contains that app's metadata, not an app inventory. [README.md](../README.md) |
| Exact installed-app query | [Confirmed app absence is represented as null](../project.catalog.json#L639) | Query an identifier the phone confirms is absent and verify that the response contains `app: null`. [README.md](../README.md) |
| Exact installed-app query | [A failed app read is not reported as absence](../project.catalog.json#L651) | Interrupt or fail the app metadata service during a query and observe an error rather than a successful `app: null` response. [README.md](../README.md) |

### Original screenshot integrity and failure isolation

Review · 8 atoms · [`original-screenshot-output`](../project.catalog.json#L665)

A successful capture preserves the phone's original PNG through the socket and file handoff. Invalid, stalled, or contended captures fail without taking ownership of the paired session.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Original PNG file export | [The exported PNG is the original full-device image](../project.catalog.json#L671) | Compare the valid PNG received from the device with the exported file byte-for-byte and verify that the full image is retained without cropping, scaling, or re-encoding. [remote-capture.md](remote-capture.md) |
| Screenshot socket framing and size limits | [Screenshot framing preserves the first binary byte after the JSON header](../project.catalog.json#L683) | Deliver a newline-terminated JSON header and initial PNG bytes in one socket read. The client must consume exactly `image_bytes` payload bytes without losing the buffered prefix. [remote-capture.md](remote-capture.md) |
| Screenshot socket framing and size limits | [The screenshot payload is capped at 64 MiB](../project.catalog.json#L695) | Supply a payload length above 64 MiB and verify that the client rejects it. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Only decodable PNGs within 16 megapixels qualify for export](../project.catalog.json#L707) | Present a truncated or malformed PNG and a decodable PNG above 16 megapixels; neither may be reported as a successful export. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Screenshot export creates a new owner-only file](../project.catalog.json#L719) | Export to a nonexistent target and inspect its access mode; repeat with an existing target and verify that the existing bytes are unchanged. [screenshot.go](../cmd/lyo-nodus-ios-ota/screenshot.go) |
| Bounded screenshot service call | [The Instruments screenshot RPC has a five-second deadline](../project.catalog.json#L731) | Stall the screenshot RPC after service setup and observe that it is bounded by the five-second RPC deadline. [remote-capture.md](remote-capture.md) |
| Bounded screenshot service call | [Screenshot failure leaves pairing and install readiness intact](../project.catalog.json#L743) | Fail an inner screenshot service call and verify that the outer session is neither closed nor reacquired and that install readiness does not change. [remote-capture.md](remote-capture.md) |
| Device-operation admission | [A screenshot request receives an explicit busy response when refused](../project.catalog.json#L755) | Request a screenshot during a conflicting device operation and observe an explicit busy rejection rather than a hanging request or an apparent capture success. [remote-capture.md](remote-capture.md) |

### Native XCTest routing and selection

Execution · 8 atoms · [`native-test-targeting`](../project.catalog.json#L769)

The daemon runs signed products through Apple services on its verified phone, and the executed tests match the requested bundle, methods, unit mode, or plan.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Verified Apple test services | [XCTest uses the existing verified device entry](../project.catalog.json#L775) | Observe testmanagerd, CoreDevice appservice, and openstdio using the install device's verified `DeviceEntry`. Verify that execution does not consult Xcode destinations, local usbmuxd, or WebDriverAgent. [remote-capture.md](remote-capture.md) |
| Verified Apple test services | [Developer services are discovered on the paired device after image mounting](../project.catalog.json#L787) | After mounting the developer image, observe discovery of the required test services through the paired phone's RSD topology. [remote-capture.md](remote-capture.md) |
| Bundle, method, and unit-test selection | [Whole-bundle mode runs the signed bundle without a method filter](../project.catalog.json#L799) | Run `run-tests --all` against a signed bundle with known test cases and compare the executed cases with the bundle's runnable cases. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Selected-method mode runs the requested methods](../project.catalog.json#L811) | Select a known subset of methods and verify that the execution results contain those methods and no unselected methods. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Skipped methods are not executed](../project.catalog.json#L823) | Exclude a known runnable method and verify that it does not execute while the remaining requested methods do. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Unit mode runs native unit tests on the paired phone](../project.catalog.json#L835) | Run `--unit` with an installed signed unit-test product and observe its cases execute on the verified device. [README.md](../README.md) |
| Xcode-generated test plan input | [Plan mode takes targets, environment, and selections from the plan](../project.catalog.json#L847) | Use an `.xctestrun` file with identifiable targets, an environment value, and method selections; compare the resolved run with all three inputs. [README.md](../README.md) |
| Xcode-generated test plan input | [Plan execution requires previously installed test products](../project.catalog.json#L859) | Reference a signed test product not installed on the phone and verify that plan mode does not run it or substitute a build or installation step. [README.md](../README.md) |

### Native interactions and test artifacts

Review · 2 atoms · [`native-test-observations`](../project.catalog.json#L873)

A physical-device run demonstrates native XCTest input and produces inspectable artifacts tied to that execution.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Native XCTest interaction | [Tap and swipe are real events from the signed XCTest runner](../project.catalog.json#L879) | Run a test with a tap and a swipe and observe the expected on-device UI changes from both events within the signed test run. [remote-capture.md](remote-capture.md) |
| Test reports and artifacts | [JUnit and existing artifacts describe the same test run](../project.catalog.json#L891) | Run a fixture that produces logs and an attachment. Parse the JUnit XML, compare its case outcomes with JSON, and inspect the associated log and attachment outputs. [README.md](../README.md) |

### Sampling attribution and measurement fidelity

Review · 7 atoms · [`sampling-measurement-fidelity`](../project.catalog.json#L905)

Process samples describe only the target PID, missing observations are not reconstructed, and device-wide metrics are not attributed to the target app.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Target process CPU and memory | [Process sampling exports measurements for the resolved PID only](../project.catalog.json#L911) | Resolve a bundle identifier and sample on the same Instruments connection while other processes are active. Verify that exported process rows contain only the target PID, CPU as a percentage of one core, and physical footprint in bytes when reported. [architecture.md](architecture.md) |
| Target process CPU and memory | [Optional launch brings the target to the foreground on an unlocked phone](../project.catalog.json#L923) | Start a process sample with `--launch` on an unlocked phone and observe the requested app in the foreground before collection. [README.md](../README.md) |
| Target process CPU and memory | [CPU warm-up is excluded from CPU observation counts](../project.catalog.json#L935) | Inspect the first process reading: it may supply memory, but it must not count as a CPU observation. Compare the CPU count with readings that actually report CPU. [architecture.md](architecture.md) |
| Target process CPU and memory | [Missing process rows are explicit rather than zero CPU](../project.catalog.json#L947) | Suspend or idle the app until its PID is omitted from updates and verify that the missing observation is indicated without a fabricated zero-CPU row. [architecture.md](architecture.md) |
| Target process CPU and memory | [iOS 27 Sysmontap receives a nonempty system attribute selection without exporting the system row](../project.catalog.json#L959) | Inspect setup on iOS 27 for the static physical memory attribute and confirm that the resulting system row is absent from exported process samples. [architecture.md](architecture.md) |
| Device metrics and app state notifications | [FPS and network observations retain device scope](../project.catalog.json#L971) | Select each metric and verify that its observations are presented as device-wide developer-service data, not measurements for the requested app. [README.md](../README.md) |
| Device metrics and app state notifications | [An app state notification identifies its reported app](../project.catalog.json#L983) | Observe a state event for an app other than the sampling target and verify that the output identifies the app reported by the event. [README.md](../README.md) |

### Sampling stream, coverage, and connection ownership

Execution · 5 atoms · [`sampling-stream-and-lifetime`](../project.catalog.json#L997)

The client can inspect actual coverage and interruptions, and sampling owns the inner developer connection only for the life of the request.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Sampling stream and coverage | [Sampling output is a bounded newline-delimited JSON stream](../project.catalog.json#L1003) | Read the stream incrementally and verify that each bounded line decodes independently as JSON without waiting for sampling to finish. [architecture.md](architecture.md) |
| Sampling stream and coverage | [The final summary reports measured coverage rather than requested duration](../project.catalog.json#L1015) | Reconcile the final observation count and first-to-last coverage with the observed stream, and check that elapsed time and dropped-message count are reported separately. [architecture.md](architecture.md) |
| Sampling stream and coverage | [An interrupted inner connection is explicit in the result](../project.catalog.json#L1027) | Interrupt the developer connection while leaving the client connected and observe an interruption indication rather than a successful report of full coverage. [README.md](../README.md) |
| Sampling connection ownership | [The setup timeout does not truncate a valid sampling interval](../project.catalog.json#L1039) | Negotiate successfully and request a duration longer than the setup timeout; observe the collector remain open through the requested interval. [architecture.md](architecture.md) |
| Sampling connection ownership | [Disconnecting the client closes only the sampling service](../project.catalog.json#L1051) | Disconnect mid-run, observe the inner connection close, and complete a subsequent app read without reacquiring RemotePairing. [architecture.md](architecture.md) |

### Paired location behavior and HTTPS authority

Review · 6 atoms · [`location-effect-and-authority`](../project.catalog.json#L1065)

Location control affects the verified phone and supports renewal and persistence without widening the optional HTTPS listener's authority.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Device-scoped location operation | [A valid location request changes the configured phone's system location](../project.catalog.json#L1071) | Apply a location through the paired daemon and observe the requested location on the verified phone; a successful client response alone is not sufficient. [README.md](../README.md) |
| Location renewal and persistence | [Renewal maintains the requested system location](../project.catalog.json#L1083) | Exercise renewal while an override remains requested and observe that the paired phone still reports the intended location after renewal. [architecture.md](architecture.md) |
| Location renewal and persistence | [Persistent location survives the end of the requesting client](../project.catalog.json#L1095) | Apply a persistent location and close the client; verify on the paired phone that the location remains in effect. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [The HTTPS listener is opt-in and bound to the host Tailnet address](../project.catalog.json#L1107) | Verify that no location HTTPS listener exists without configuration, and that enabling it binds to the configured Tailnet address rather than all interfaces. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [HTTPS location authorization is scoped to the device](../project.catalog.json#L1119) | Submit a valid location request with the configured device's credential, then with no credential and with one scoped to a different device. Only the first may be authorized. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [A location credential does not grant other daemon capabilities](../project.catalog.json#L1131) | Using a valid location credential, attempt app management, file reads, and arbitrary developer-service calls; none may be dispatched through HTTPS. [architecture.md](architecture.md) |

### Source provenance and build verification

Review · 4 atoms · [`source-and-build-verification`](../project.catalog.json#L1145)

The release candidate can be traced to the pinned and patched dependency and to its build metadata, with repository tests reviewed separately from physical-device evidence.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Pinned Link Core dependency and notices | [Link Core uses the pinned go-ios commit and repository patch](../project.catalog.json#L1151) | Compare the upstream revision and patch used in the build with the repository's exact pin and downstream patch; a moving upstream reference is not sufficient. [architecture.md](architecture.md) |
| Pinned Link Core dependency and notices | [The derived Link Core code retains go-ios attribution and MIT terms](../project.catalog.json#L1163) | Review the notices accompanying the derived code for the upstream copyright and MIT permission and warranty terms. [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) |
| Build identity and repository tests | [The candidate executable is identified by its build metadata](../project.catalog.json#L1175) | Build the named macOS executable through the repository build entry point and identify the candidate using executable build metadata, not the README's documentation revision. [architecture.md](architecture.md) |
| Build identity and repository tests | [Repository tests provide inspectable build verification](../project.catalog.json#L1187) | Run the repository test entry point and inspect its exit result and failing checks, if any. Do not use that result as evidence of roaming or actual phone behavior. [test.sh](../scripts/test.sh) |

### Artifact handoff and independent macOS installation

Delivery · 3 atoms · [`macos-release-handoff`](../project.catalog.json#L1201)

Each Mac receives a corresponding published binary and receipt, runs its own unprivileged service, and retains local ownership of its Apple pairing.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Chicago Garage artifact handoff | [The binaries delivered to the two Macs match their Garage publication](../project.catalog.json#L1207) | Compare each delivered binary and receipt with the corresponding release artifact and receipt in Chicago's Garage repos storage. [README.md](../README.md) |
| Chicago Garage artifact handoff | [Pairing material is outside the artifact handoff](../project.catalog.json#L1219) | Inspect the release handoff and verify that neither Mac depends on Garage for its Apple pairing identity or active tunnel. [architecture.md](architecture.md) |
| Unprivileged macOS service installation | [Launchd runs Lyo Nodus iOS OTA as the Mac owner](../project.catalog.json#L1231) | Use the install entry point and inspect the launchd-managed process: it must execute the delivered `lyo-nodus-ios-ota` binary under the owning user, not root. [install.sh](../scripts/install.sh) |
