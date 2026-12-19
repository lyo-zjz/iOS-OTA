---
name: Project Structure
revision: 3.1.0
revised_at: 2026-12-19
status: authoritative
source_revision: c7cb2eeddefa4472a34dd6f5bb65b590057b2e38
analysis_model: gpt-6.2-sol
reasoning_effort: xhigh
---

# iOS OTA — Project structure

Enable operators to install and verify Xcode-signed iOS apps, recognize screen text and control the phone from a Mac, preview live video, capture screenshots, swipe directly, run native XCTest, sample diagnostics, and control system location through one authenticated macOS bridge to a paired iPhone.

## Boundaries

- Xcode builds and signs apps and test runners. iOS OTA consumes those products; it does not make the phone a native remote Xcode Run Destination.
- Each unprivileged macOS daemon owns one configured iPhone and its verified Apple RemotePairing session. Tailscale supplies reachability, not pairing or app-management authority.
- The Macs and iPhone may be on different physical networks but must be online in the same Tailnet. The bridge must first become active while iOS exposes RemotePairing.
- Device-operation CLI commands use a profile-scoped, owner-only Unix socket. The optional Tailnet HTTPS endpoint is limited to location control with a device-scoped credential.
- Remote capture and testing use Apple developer services on the verified device, not local usbmuxd, WebDriverAgent, or a persistent phone-control server. Native energy traces remain a Performance Trace or Instruments workflow.
- Chicago Garage repos storage publishes binaries and receipts. The two Macs run and are paired independently; publication does not own either pairing or tunnel.

## Modules and components

Each module owns a product outcome or system invariant. A component owns a testable responsibility within its module. An atom records one acceptance condition. Gates organize those conditions by delivery stage.

### Operator workflow and local control

Owns setup from pairing bootstrap and bridge activation through local command use. Xcode builds and signs the products; installed-app readback does not establish that the app launches or that its UI works. Coordinates Xcode handoff, profile selection, local access, and daemon-reported readiness. Operators could target the wrong bridge or mistake installation for a successful run. [Source](../README.md).

#### Bridge profile configuration

Validates profile settings and binds daemon startup and client requests to the configured phone and corresponding local socket. Startup and short-lived clients must resolve the same profile and socket. A command could reach a daemon for the wrong phone. [Source](../internal/linkcore/config.go).

#### Owner-only local command interface

Serves device commands and status through the selected daemon's owner-only Unix socket. Clients observe activation from daemon snapshots, not from socket reachability, and never take ownership of the device session. Command dispatch and status observation share one profile-scoped permission boundary. Unauthorized local clients could control the phone, or operators could act on false readiness. [Source](../internal/linkcore/control.go).

### Authenticated iPhone bridge

Owns one daemon's verified session with its configured iPhone. Tailscale supplies unicast reachability across networks: an active bridge can serve a roaming phone, but cold activation still requires an exposed and verified RemotePairing service. Coordinates pairing, the data tunnel, verified discovery, and operation admission across network changes. Device operations could lose their verified target or become unavailable after a network change. [Source](architecture.md).

#### Apple pairing identity and activation

Verifies the configured phone over Apple RemotePairing at activation and keeps the two Macs' Apple pairing identities independent. Cold activation depends on service availability and verification against the local Mac's pairing identity. A daemon could activate without verifying the intended phone or depend on the other Mac's pairing. [Source](architecture.md).

#### Userspace data tunnel and verified device discovery

Maintains the TLS-PSK userspace data path for one phone and derives device identity and OS version from authenticated RSD. Caps the outbound queue at 16,384 packets and enables TCP selective acknowledgements. Authenticated discovery, packet buffering, and transport behavior share one data-path lifecycle. Developer services could lose a verified route, or bulk transfers could exhaust the queue. [Source](architecture.md).

#### Device-operation admission

Serializes app lifecycle requests on the verified phone and returns an explicit busy response when a screenshot cannot be admitted. One admission policy coordinates app lifecycle and screenshot callers on the same device. App operations could race, or screenshot contention could look like an unexplained failure. [Source](architecture.md).

### Signed app lifecycle and installed identity

Owns signed app intake, installation and removal on the paired phone, and exact phone-side identity readback. Correlates identity from a local signed product with the verified phone's mutation and query results. Operators could mistake a successful transfer for installation of the intended version and build. [Source](architecture.md).

#### Signed app input contract

Rejects unsigned inputs and derives a valid bundle identifier, version, and build from the supplied app for later verification. ValidateApp checks signing and bundle metadata before any phone-side mutation. An invalid product could reach installation or supply an unreliable expected identity. [Source](../internal/linkcore/app.go).

#### Paired install and removal

Targets installation and removal at the daemon's verified phone and the requested app. Reports installation success only when the phone reports the exact expected bundle identifier, version, and build. Installation spans a device mutation and a separate readback check against the signed input identity. The wrong app could be removed, or a stale installation could be reported as current. [Source](../internal/linkcore/app.go).

#### Exact installed-app query

Returns metadata only for the requested app, reports confirmed absence as null, and keeps query or service failures distinct from absence. The query distinguishes an exact match, confirmed absence, and failure without changing the device. Operators could draw the wrong conclusion about what is installed. [Source](../README.md).

### Remote screenshot capture

Delivers an original full-device PNG from the verified phone to a new local file without changing bridge readiness when capture fails. Coordinates an isolated device RPC with bounded local transfer and file export. Operators would lose a faithful record of the phone's screen. [Source](remote-capture.md).

#### Bounded screenshot service call

Captures through the verified phone's Instruments channel with a five-second RPC deadline. A capture failure stays within that service and leaves pairing and install readiness intact. The Instruments call has a deadline and failure lifecycle separate from the paired bridge. A stalled capture could block the operator or disrupt unrelated device operations. [Source](remote-capture.md).

#### Original PNG file export

Reads one JSON header and an exact-length PNG body capped at 64 MiB, preserving bytes already buffered after the header. Exports only decodable PNGs within 16 megapixels and writes the original bytes to a new owner-only file without overwriting an existing file. One socket-to-file interface enforces framing, decode limits, and exclusive file creation. A capture could be corrupted, expose screen contents, or overwrite an existing file. [Source](../cmd/lyo-nodus-ios-ota/screenshot.go).

### Control

Run local commands, read the live screen and verify actions on the existing authenticated connection. [Source](control.md).

### Video

The local owner can preview the encoded iPhone display, request a decoded frame and control the touchscreen over one authenticated tunnel. Video is opt-in and time-limited. [Source](remote-capture.md#video).

### Swipe

The owner can drag the paired iPhone's touchscreen directly over the active tunnel. Touchscreen discovery, bounded motion, release, optional sampling and a transport receipt belong to the same serialized operation. Operators verify the result on the screen. [Source](../internal/linkcore/swipe.go).

### Remote native XCTest

Runs signed XCTest products on the verified iPhone and returns native results and artifacts from that execution. Each run coordinates Apple test services, test selection, runner execution, and result collection. Operators could not run or assess native tests on the paired phone. [Source](remote-capture.md).

#### Verified Apple test services

Uses testmanagerd, CoreDevice appservice, and openstdio on the existing verified RSD device, including developer-service discovery after image mounting. Tap and swipe events originate inside the signed XCTest runner, not a general-purpose input service. Image mounting, service discovery, runner launch, and I/O must stay on the same verified device. Tests could target the wrong device or execute outside the signed runner's interaction boundary. [Source](remote-capture.md).

#### Bundle, method, and unit-test selection

Supports unfiltered whole-bundle runs, method inclusion and exclusion, and native unit tests on the phone. Plan mode takes targets, environment, and selections from an Xcode-generated .xctestrun file whose signed products must already be installed. Explicit CLI choices and plan inputs both resolve to a defined native run without taking over Xcode's build and signing role. A run could silently execute the wrong targets or methods. [Source](../cmd/lyo-nodus-ios-ota/xctest.go).

#### Test reports and artifacts

Returns JUnit XML alongside JSON results, logs, and attachments from the same native test run. Multiple report formats and collected artifacts must stay associated with one execution. Automation and operators could reach different conclusions about the same run. [Source](../cmd/lyo-nodus-ios-ota/xctest.go).

### Remote developer diagnostics sampling

Collects process and device observations from the verified phone and reports what was actually measured during the sampling interval. Coordinates process attribution, device-scoped observations, and a timed inner service with explicit coverage. Operators could attribute activity to the wrong app or assume an observation gap was covered. [Source](architecture.md).

#### Target process CPU and memory

Resolves the target app to a PID and reports only that PID's CPU and memory on the same Instruments connection. Handles iOS 27 Sysmontap setup, optional foreground launch on an unlocked phone, CPU warm-up, and missing process rows without treating them as zero CPU. PID resolution, service setup, row filtering, and CPU observation counts must agree within one session. The reported CPU or memory could belong to a different process or understate activity. [Source](architecture.md).

#### Device metrics and app state notifications

Reports FPS and network measures as device-scoped and attributes each app-state notification to the app that the notification identifies. Device metrics and app-state notifications use different attribution rules even when reported together. Whole-device activity or another app's state could be blamed on the sampled process. [Source](../README.md).

#### Sampling stream and coverage

Streams bounded newline-delimited JSON and summarizes elapsed time, observation counts, measured coverage, and dropped messages. Limits the setup timeout to negotiation, reports inner-service interruptions, and closes only that service on client disconnect. Negotiation, timed collection, output bounds, cancellation, and final accounting belong to one sampling session. A shortened run could appear complete, or a client disconnect could tear down the bridge. [Source](architecture.md).

### Paired phone system location

As of iOS OTA 2.23.0, location control is available directly on the
owner socket of every paired profile. The optional HTTPS listener
shares the local worker. The CLI can export a client connection for
an existing listener without changing its certificate.

Controls system location on the daemon's verified phone, with daemon-owned lifetime and an explicitly configured location-only Tailnet entry point. Separates the lifetime of the device's location state from that of both local and remote requesters. Location could affect the wrong phone, reset unexpectedly, or be exposed to an unauthorized caller. [Source](architecture.md).

#### Location renewal and persistence

Applies valid coordinates to the configured, verified phone and owns renewal and persistent mode after the requesting client exits. Initial application and later renewal use the same daemon-owned location session and device identity. A location could be applied to the wrong target or lapse when the client disconnects. [Source](../internal/linkcore/location.go).

#### Location-only Tailnet HTTPS interface

Enables HTTPS only when configured, binds it to the host Tailnet address, and authenticates a device-scoped credential for location only. It does not expose app management, file reads, or arbitrary developer services. The listener's bind address, credential scope, and allowed operations form a separate network trust boundary. A remote caller could change location without authority or gain broader daemon access. [Source](architecture.md).

### Build, publication, and macOS service delivery

Owns source provenance, build and repository test entry points, artifact handoff, and installation as an unprivileged macOS service. Links reproducible source inputs and identifiable artifacts to independent service installations on the two Macs. Operators could deploy an untraceable binary or make bridge operation depend on release storage. [Source](architecture.md).

#### Pinned Link Core dependency and notices

Defines the pinned upstream go-ios revision and repository-owned patch, and retains go-ios attribution and MIT terms for the derived Link Core code. The upstream pin, downstream patch, and notices must identify the same derived code. The assembled source could drift from its declared origin or lose required attribution. [Source](../THIRD_PARTY_NOTICES.md).

#### Build identity and repository tests

Produces a candidate executable identifiable by its build metadata and provides inspectable repository test evidence distinct from on-device acceptance. Connects build identity with repository test entry points without treating test results as physical-device evidence. Operators could not identify the candidate or tell which checks were actually performed. [Source](../scripts/build.sh).

#### Chicago Garage artifact handoff

Defines Garage repos storage as the publication point for binaries and receipts, with the two Macs receiving binaries that match the publication. Excludes pairing material and live tunnels from the handoff. One artifact publication must account for two deliveries without assuming either Mac's runtime identity. The Macs could receive different binaries, or pairing material could enter shared release storage. [Source](../README.md).

#### Unprivileged macOS service installation

Installs Lyo Nodus iOS OTA through launchd as the Mac owner's user service, with pairing and operation independent of release storage. The installer hands an artifact to a per-user launchd lifecycle that is independent on each Mac. The daemon could run with unnecessary privileges or stop working when publication storage is unavailable. [Source](../scripts/install.sh).

## Gates and atomic acceptance conditions

### Operator setup and owner-only access

Solution · 6 atoms · [`operator-workflow-and-access`](../project.catalog.json#L343)

The setup guide leads to the intended profile, and device commands and status observations use that profile's owner-only interface.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Operator workflow and local control | [Setup separates bridge activation from Xcode build and signing](../project.catalog.json#L349) | Follow the guide from pairing and bridge activation to installation of a signed `.app`; no step requires the phone to appear as a remote Xcode Run Destination. [README.md](../README.md) |
| Operator workflow and local control | [Readback guidance does not promise launch or UI validation](../project.catalog.json#L361) | Confirm the guide describes `app-read` as installed identity evidence only and directs the operator to a separate workflow for native tests. [README.md](../README.md) |
| Bridge profile configuration | [The selected bridge profile determines which daemon Unix socket local device commands use.](../project.catalog.json#L373) | Select two distinct profiles and verify that each client resolves its corresponding socket; a request for one profile must not be routed to the other daemon. [profile.example.json](../config/profile.example.json) |
| Owner-only local command interface | [Device commands require access to the owner's Unix socket](../project.catalog.json#L385) | Send a command through the selected profile as the owner, then verify that another local account cannot connect to that socket. [architecture.md](architecture.md) |
| Owner-only local command interface | [Watch reports activation from the selected daemon's status snapshots, not from socket reachability.](../project.catalog.json#L397) | Observe the selected profile before and after its session becomes verified. Any `active` observation must come from that profile's daemon, not merely from the phone being reachable. [watch.go](../internal/linkcore/watch.go) |
| Control | [Control separates session continuity, operation delivery and observed results](../project.catalog.json#L409) | Compare session IDs across operations. Check that only an observed postcondition marks input as verified. [control.md](control.md) |

### Verified device session and cross-network operation

Execution · 5 atoms · [`verified-paired-session`](../project.catalog.json#L423)

Cold activation requires Apple verification, the paired data path identifies the configured device, and that active bridge remains usable when the phone changes physical networks.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Apple pairing identity and activation | [Cold activation requires an exposed and verified RemotePairing service](../project.catalog.json#L429) | Start without a warm session. Tailnet reachability alone must not yield `active`; verify activation after the configured phone exposes RemotePairing and passes authentication. [README.md](../README.md) |
| Apple pairing identity and activation | [The two Macs have distinct Apple pairings](../project.catalog.json#L441) | Confirm the MacBook pairing is shown as iOS OTA and the independently paired Mac mini entry as iOS OTA Mac Mini, with neither Mac using the other's pairing identity. [README.md](../README.md) |
| Userspace data tunnel and verified device discovery | [The daemon maintains one authenticated data path for one phone](../project.catalog.json#L453) | Observe one verified control connection, one TLS-PSK data connection, and one userspace RSD topology for the active profile. [architecture.md](architecture.md) |
| Userspace data tunnel and verified device discovery | [Device identity and OS version come from authenticated RSD](../project.catalog.json#L465) | Compare the `DeviceEntry` used for installation and developer services and confirm that its device OS version came from the authenticated RSD handshake. [remote-capture.md](remote-capture.md) |
| Authenticated iPhone bridge | [An active bridge serves requests after the phone roams](../project.catalog.json#L477) | Activate the bridge while RemotePairing is exposed, move the phone from Wi-Fi to cellular with both peers still online in the same Tailnet, and complete an app read through the existing bridge. [README.md](../README.md) |

### Userspace bulk-transfer bounds

Review · 2 atoms · [`tunnel-transfer-bounds`](../project.catalog.json#L491)

The transport has the documented bounded queue and TCP loss-recovery configuration without making a throughput guarantee for other networks.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Userspace data tunnel and verified device discovery | [The userspace outbound queue is capped at 16,384 packets](../project.catalog.json#L497) | Inspect the effective queue capacity and exercise saturation; queued packets must not grow beyond 16,384. [architecture.md](architecture.md) |
| Userspace data tunnel and verified device discovery | [TCP selective acknowledgements are enabled in the userspace tunnel](../project.catalog.json#L509) | Inspect effective TCP settings or a connection negotiation on the userspace path and confirm that SACK is enabled there. [architecture.md](architecture.md) |

### Signed app changes and exact installed identity

Execution · 8 atoms · [`exact-app-lifecycle`](../project.catalog.json#L523)

Only valid signed inputs are accepted for installation, lifecycle operations use the paired device, and readback distinguishes identity, absence, and failure.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Signed app input contract | [Install rejects an unsigned app input](../project.catalog.json#L529) | Submit an unsigned `.app` and verify that it fails validation rather than being reported as installed. [README.md](../README.md) |
| Signed app input contract | [Install input supplies a valid bundle identifier, version, and build](../project.catalog.json#L541) | Exercise app metadata fixtures with valid, missing, and malformed identity values; verify that only valid identity triples are accepted for comparison. [app_test.go](../internal/linkcore/app_test.go) |
| Paired install and removal | [Install reports success only if the verified phone's installed-app readback exactly matches the input app's bundle identifier, version, and build.](../project.catalog.json#L553) | Compare the signed input with phone-side readback. Matching bundle identifier, version, and build permits success; a mismatch in any one field must not. [README.md](../README.md) |
| Paired install and removal | [App removal targets the verified phone and requested app](../project.catalog.json#L565) | Request removal through the owner socket and verify that the daemon addresses that app on its configured phone, not another Tailnet device. [architecture.md](architecture.md) |
| Device-operation admission | [App lifecycle requests do not execute concurrently on the device](../project.catalog.json#L577) | Submit overlapping app lifecycle requests for one profile and observe that their device-side work is serialized. [architecture.md](architecture.md) |
| Exact installed-app query | [App read returns only the requested app's metadata](../project.catalog.json#L589) | Query an installed bundle identifier on a phone with multiple apps and verify that the response contains that app's metadata, not an app inventory. [README.md](../README.md) |
| Exact installed-app query | [Confirmed app absence is represented as null](../project.catalog.json#L601) | Query an identifier the phone confirms is absent and verify that the response contains `app: null`. [README.md](../README.md) |
| Exact installed-app query | [A failed app read is not reported as absence](../project.catalog.json#L613) | Interrupt or fail the app metadata service during a query and observe an error rather than a successful `app: null` response. [README.md](../README.md) |

### Original screenshot integrity and failure isolation

Review · 10 atoms · [`original-screenshot-output`](../project.catalog.json#L627)

A successful capture preserves the phone's original PNG through the socket and file handoff. Invalid, stalled, or contended captures fail without taking ownership of the paired session.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Original PNG file export | [The exported PNG is the original full-device image](../project.catalog.json#L633) | Compare the valid PNG received from the device with the exported file byte-for-byte and verify that the full image is retained without cropping, scaling, or re-encoding. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Screenshot framing preserves the first binary byte after the JSON header](../project.catalog.json#L645) | Deliver a newline-terminated JSON header and initial PNG bytes in one socket read. The client must consume exactly `image_bytes` payload bytes without losing the buffered prefix. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [The screenshot payload is capped at 64 MiB](../project.catalog.json#L657) | Supply a payload length above 64 MiB and verify that the client rejects it. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Screenshot export rejects data that is not a decodable PNG.](../project.catalog.json#L669) | Present a truncated or malformed PNG and a decodable PNG above 16 megapixels; neither may be reported as a successful export. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Screenshot export rejects PNGs above 16 megapixels.](../project.catalog.json#L681) | Present a truncated or malformed PNG and a decodable PNG above 16 megapixels; neither may be reported as a successful export. [remote-capture.md](remote-capture.md) |
| Original PNG file export | [Screenshot export creates a new file without overwriting an existing file.](../project.catalog.json#L693) | Export to a nonexistent target and inspect its access mode; repeat with an existing target and verify that the existing bytes are unchanged. [screenshot.go](../cmd/lyo-nodus-ios-ota/screenshot.go) |
| Original PNG file export | [Screenshot export creates the file with owner-only permissions.](../project.catalog.json#L705) | Export to a nonexistent target and inspect its access mode; repeat with an existing target and verify that the existing bytes are unchanged. [screenshot.go](../cmd/lyo-nodus-ios-ota/screenshot.go) |
| Bounded screenshot service call | [The Instruments screenshot RPC has a five-second deadline](../project.catalog.json#L717) | Stall the screenshot RPC after service setup and observe that it is bounded by the five-second RPC deadline. [remote-capture.md](remote-capture.md) |
| Bounded screenshot service call | [Screenshot failure leaves pairing and install readiness intact](../project.catalog.json#L729) | Fail an inner screenshot service call and verify that the outer session is neither closed nor reacquired and that install readiness does not change. [remote-capture.md](remote-capture.md) |
| Device-operation admission | [A screenshot request that cannot be admitted receives an explicit busy response.](../project.catalog.json#L741) | Request a screenshot during a conflicting device operation and observe an explicit busy rejection rather than a hanging request or an apparent capture success. [remote-capture.md](remote-capture.md) |

### Native XCTest routing and selection

Execution · 8 atoms · [`native-test-targeting`](../project.catalog.json#L755)

The daemon runs signed products through Apple services on its verified phone, and the executed tests match the requested bundle, methods, unit mode, or plan.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Verified Apple test services | [XCTest targets the phone using the existing verified RSD device entry.](../project.catalog.json#L761) | Observe testmanagerd, CoreDevice appservice, and openstdio using the install device's verified `DeviceEntry`. Verify that execution does not consult Xcode destinations, local usbmuxd, or WebDriverAgent. [remote-capture.md](remote-capture.md) |
| Verified Apple test services | [Developer services are discovered on the paired device after image mounting](../project.catalog.json#L773) | After mounting the developer image, observe discovery of the required test services through the paired phone's RSD topology. [remote-capture.md](remote-capture.md) |
| Bundle, method, and unit-test selection | [Whole-bundle mode runs the signed bundle without a method filter](../project.catalog.json#L785) | Run `run-tests --all` against a signed bundle with known test cases and compare the executed cases with the bundle's runnable cases. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Selected-method mode runs the requested methods](../project.catalog.json#L797) | Select a known subset of methods and verify that the execution results contain those methods and no unselected methods. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Skipped methods are not executed](../project.catalog.json#L809) | Exclude a known runnable method and verify that it does not execute while the remaining requested methods do. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Unit mode runs native unit tests on the paired phone](../project.catalog.json#L821) | Run `--unit` with an installed signed unit-test product and observe its cases execute on the verified device. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Plan mode takes targets, environment, and test selections from the Xcode-generated .xctestrun file.](../project.catalog.json#L833) | Use an `.xctestrun` file with identifiable targets, an environment value, and method selections; compare the resolved run with all three inputs. [README.md](../README.md) |
| Bundle, method, and unit-test selection | [Plan execution requires previously installed test products](../project.catalog.json#L845) | Reference a signed test product not installed on the phone and verify that plan mode does not run it or substitute a build or installation step. [README.md](../README.md) |

### Native interactions and test artifacts

Review · 3 atoms · [`native-test-observations`](../project.catalog.json#L859)

A physical-device run demonstrates native XCTest input and produces inspectable artifacts tied to that execution.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Verified Apple test services | [An XCTest tap generates a real tap event on the paired phone from within the signed runner.](../project.catalog.json#L865) | Run a test with a tap and a swipe and observe the expected on-device UI changes from both events within the signed test run. [remote-capture.md](remote-capture.md) |
| Verified Apple test services | [An XCTest swipe generates a real swipe event on the paired phone from within the signed runner.](../project.catalog.json#L877) | Run a test with a tap and a swipe and observe the expected on-device UI changes from both events within the signed test run. [remote-capture.md](remote-capture.md) |
| Test reports and artifacts | [JUnit XML and any returned JSON results, logs, and attachments describe the same native XCTest run.](../project.catalog.json#L889) | Run a fixture that produces logs and an attachment. Parse the JUnit XML, compare its case outcomes with JSON, and inspect the associated log and attachment outputs. [README.md](../README.md) |

### Sampling attribution and measurement fidelity

Review · 9 atoms · [`sampling-measurement-fidelity`](../project.catalog.json#L903)

Process samples describe only the target PID, missing observations are not reconstructed, and device-wide metrics are not attributed to the target app.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Target process CPU and memory | [Process CPU and memory measurements are exported only for the target app's resolved PID.](../project.catalog.json#L909) | Resolve a bundle identifier and sample on the same Instruments connection while other processes are active. Verify that exported process rows contain only the target PID, CPU as a percentage of one core, and physical footprint in bytes when reported. [architecture.md](architecture.md) |
| Target process CPU and memory | [Optional launch brings the target to the foreground on an unlocked phone](../project.catalog.json#L921) | Start a process sample with `--launch` on an unlocked phone and observe the requested app in the foreground before collection. [README.md](../README.md) |
| Target process CPU and memory | [CPU warm-up is excluded from CPU observation counts](../project.catalog.json#L933) | Inspect the first process reading: it may supply memory, but it must not count as a CPU observation. Compare the CPU count with readings that actually report CPU. [architecture.md](architecture.md) |
| Target process CPU and memory | [Missing process rows are explicit rather than zero CPU](../project.catalog.json#L945) | Suspend or idle the app until its PID is omitted from updates and verify that the missing observation is indicated without a fabricated zero-CPU row. [architecture.md](architecture.md) |
| Target process CPU and memory | [iOS 27 Sysmontap receives a nonempty system attribute selection during setup.](../project.catalog.json#L957) | Inspect setup on iOS 27 for the static physical memory attribute and confirm that the resulting system row is absent from exported process samples. [architecture.md](architecture.md) |
| Target process CPU and memory | [Process sampling does not export the system row returned by iOS 27 Sysmontap.](../project.catalog.json#L969) | Inspect setup on iOS 27 for the static physical memory attribute and confirm that the resulting system row is absent from exported process samples. [architecture.md](architecture.md) |
| Device metrics and app state notifications | [FPS observations retain device scope.](../project.catalog.json#L981) | Select each metric and verify that its observations are presented as device-wide developer-service data, not measurements for the requested app. [README.md](../README.md) |
| Device metrics and app state notifications | [Network observations retain device scope.](../project.catalog.json#L993) | Select each metric and verify that its observations are presented as device-wide developer-service data, not measurements for the requested app. [README.md](../README.md) |
| Device metrics and app state notifications | [Each reported app-state notification is attributed to the app identified by the source notification.](../project.catalog.json#L1005) | Observe a state event for an app other than the sampling target and verify that the output identifies the app reported by the event. [README.md](../README.md) |

### Sampling stream, coverage, and connection ownership

Execution · 5 atoms · [`sampling-stream-and-lifetime`](../project.catalog.json#L1019)

The client can inspect actual coverage and interruptions, and sampling owns the inner developer connection only for the life of the request.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Sampling stream and coverage | [Sampling output is a bounded newline-delimited JSON stream](../project.catalog.json#L1025) | Read the stream incrementally and verify that each bounded line decodes independently as JSON without waiting for sampling to finish. [architecture.md](architecture.md) |
| Sampling stream and coverage | [The final summary reports measured coverage rather than requested duration](../project.catalog.json#L1037) | Reconcile the final observation count and first-to-last coverage with the observed stream, and check that elapsed time and dropped-message count are reported separately. [architecture.md](architecture.md) |
| Sampling stream and coverage | [An interrupted inner connection is explicit in the result](../project.catalog.json#L1049) | Interrupt the developer connection while leaving the client connected and observe an interruption indication rather than a successful report of full coverage. [README.md](../README.md) |
| Sampling stream and coverage | [The setup timeout does not truncate a valid sampling interval](../project.catalog.json#L1061) | Negotiate successfully and request a duration longer than the setup timeout; observe the collector remain open through the requested interval. [architecture.md](architecture.md) |
| Sampling stream and coverage | [Disconnecting the client closes only the sampling service](../project.catalog.json#L1073) | Disconnect mid-run, observe the inner connection close, and complete a subsequent app read without reacquiring RemotePairing. [architecture.md](architecture.md) |

### Paired location behavior and HTTPS authority

Review · 7 atoms · [`location-effect-and-authority`](../project.catalog.json#L1087)

Location control affects the verified phone and supports renewal and persistence without widening the optional HTTPS listener's authority.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Location renewal and persistence | [A valid location request sets the configured phone's system location to the requested coordinates.](../project.catalog.json#L1093) | Apply a location through the paired daemon and observe the requested location on the verified phone; a successful client response alone is not sufficient. [README.md](../README.md) |
| Location renewal and persistence | [Renewal maintains the requested system location](../project.catalog.json#L1105) | Exercise renewal while an override remains requested and observe that the paired phone still reports the intended location after renewal. [architecture.md](architecture.md) |
| Location renewal and persistence | [Persistent location survives the end of the requesting client](../project.catalog.json#L1117) | Apply a persistent location and close the client; verify on the paired phone that the location remains in effect. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [The location HTTPS listener is disabled unless explicitly configured.](../project.catalog.json#L1129) | Verify that no location HTTPS listener exists without configuration, and that enabling it binds to the configured Tailnet address rather than all interfaces. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [When enabled, the location HTTPS listener binds only to the host's Tailnet address.](../project.catalog.json#L1141) | Verify that no location HTTPS listener exists without configuration, and that enabling it binds to the configured Tailnet address rather than all interfaces. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [HTTPS location authorization is scoped to the device](../project.catalog.json#L1153) | Submit a valid location request with the configured device's credential, then with no credential and with one scoped to a different device. Only the first may be authorized. [architecture.md](architecture.md) |
| Location-only Tailnet HTTPS interface | [A location credential does not grant other daemon capabilities](../project.catalog.json#L1165) | Using a valid location credential, attempt app management, file reads, and arbitrary developer-service calls; none may be dispatched through HTTPS. [architecture.md](architecture.md) |

### Source provenance and build verification

Review · 4 atoms · [`source-and-build-verification`](../project.catalog.json#L1179)

The release candidate can be traced to the pinned and patched dependency and to its build metadata, with repository tests reviewed separately from physical-device evidence.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Pinned Link Core dependency and notices | [Link Core uses the pinned go-ios commit and repository patch](../project.catalog.json#L1185) | Compare the upstream revision and patch used in the build with the repository's exact pin and downstream patch; a moving upstream reference is not sufficient. [architecture.md](architecture.md) |
| Pinned Link Core dependency and notices | [The derived Link Core code retains go-ios attribution and MIT terms](../project.catalog.json#L1197) | Review the notices accompanying the derived code for the upstream copyright and MIT permission and warranty terms. [THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md) |
| Build identity and repository tests | [The candidate executable is identified by its build metadata](../project.catalog.json#L1209) | Build the named macOS executable through the repository build entry point and identify the candidate using executable build metadata, not the README's documentation revision. [architecture.md](architecture.md) |
| Build identity and repository tests | [Repository tests provide inspectable build verification](../project.catalog.json#L1221) | Run the repository test entry point and inspect its exit result and failing checks, if any. Do not use that result as evidence of roaming or actual phone behavior. [test.sh](../scripts/test.sh) |

### Artifact handoff and independent macOS installation

Delivery · 3 atoms · [`macos-release-handoff`](../project.catalog.json#L1235)

Each Mac receives a corresponding published binary and receipt, runs its own unprivileged service, and retains local ownership of its Apple pairing.

| Owner | Atom | Acceptance condition |
| --- | --- | --- |
| Chicago Garage artifact handoff | [The binaries delivered to the two Macs match their Garage publication](../project.catalog.json#L1241) | Compare each delivered binary and receipt with the corresponding release artifact and receipt in Chicago's Garage repos storage. [README.md](../README.md) |
| Chicago Garage artifact handoff | [Pairing material is outside the artifact handoff](../project.catalog.json#L1253) | Inspect the release handoff and verify that neither Mac depends on Garage for its Apple pairing identity or active tunnel. [architecture.md](architecture.md) |
| Unprivileged macOS service installation | [Launchd runs Lyo Nodus iOS OTA as the Mac owner](../project.catalog.json#L1265) | Use the install entry point and inspect the launchd-managed process: it must execute the delivered `lyo-nodus-ios-ota` binary under the owning user, not root. [install.sh](../scripts/install.sh) |
