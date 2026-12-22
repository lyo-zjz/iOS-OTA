# Remote Capture

Document revision: 2.5.0
Revised: 2026-12-22
Status: current iOS OTA capture contract

The earlier preview preparation restriction is superseded by the activation
record in [Architecture](architecture.md#ios-ota-130-location-acceptance-2026-09-12).
Historical preview evidence below retains the service names and versions used
at each checkpoint; it is not an instruction to restore an older daemon.

## Scope and transport

Live Control defaults to periodic Instruments pictures on the existing
native input session. It opens no display or audio service. Explicit
`--live --stream`, video previews, VNC and Web still share the display.
Use [Live observation](control.md#live-observation) when the phone's
microphone or camera must remain available.

iOS OTA uses the pinned Link Core dependency on its existing authenticated
Tailnet userspace tunnel. Screenshot, Universal HID, testmanagerd, CoreDevice appservice and
openstdio receive the same verified DeviceEntry as installation. Device OS
version comes from the authenticated RSD handshake. Remote test execution does
not consult Xcode destinations or local usbmuxd. WebDriverAgent is not used.

Direct scrolling uses the paired developer service on iOS 27. The separate
native test workflow requires a signed test bundle. Test methods and XCTest queries belong
to the runner. [Control](control.md) handles live recognition and remote
accessibility inspection on the Mac.

For agents operating during a display conflict, [native
Control](control.md#one-image-without-display-sharing) can request a single
image on demand without giving up its input session.

## Video

Use Video on an unlocked portrait iPhone with Developer Mode and the
developer image available. The paired Mac receives the iPhone's encoded
main display. There is no phone-side installation or XCTest dependency.
Finish video before using the microphone or camera. iOS can refuse a
stream while a sensor is in use, and an active stream can affect capture.

~~~sh
"$OTA" video --profile "$profile" --check
"$OTA" video --profile "$profile" --duration 15s
"$OTA" video --profile "$profile" --duration 60s --preview
"$OTA" video --profile "$profile" --duration 60s --control
~~~

The check verifies service discovery without starting a stream. The
default run receives and decodes video, reports timing and traffic,
and discards the images on exit. The duration defaults to 30 seconds
and accepts whole seconds from 1 to 1800. A local preview presents the
live display on the Mac. Use a click or drag inside the phone image.
Press, drag and release in real time. Interrupting a stroke asks
the service to lift without repeating the movement. Close the preview or
interrupt the command to finish early. For continuous input via the
terminal, see [Live pointer](control.md#live-pointer).

Control mode accepts one JSON object per line on stdin. Wait for
`video_ready`, inspect a current frame and confirm the expected app,
orientation and target before touching. Coordinates follow Swipe. Keep
one gesture in flight. An input receipt confirms dispatch only. Inspect
a subsequent frame to confirm the result. Never replay a partial gesture.

~~~jsonl
{"action":"frame","output":"/private/tmp/ios-ota-before.png"}
{"action":"tap","point":[0.33,0.96]}
{"action":"swipe","from":[0.77,0.51],"to":[0.23,0.51],"duration_ms":450}
{"action":"frame","output":"/private/tmp/ios-ota-after.png"}
{"action":"stop"}
~~~

Only an explicit frame request writes a new owner-only PNG on the Mac.
It uses the most recent decoded video image, with its original frame
sequence and receive time. Use Screenshot when original device pixels
are required. Closing control input ends capture. Video leaves audio,
clipboard, location and unrelated app operations alone. [Control](control.md)
offers opt-in system output and temporary clipboard changes for interactive
sessions. The two functions have independent switches.

In 2.17.2 the Mac retains the selected video buffer and its dimensions
together. Image I/O encodes and [finalizes the PNG](https://developer.apple.com/documentation/imageio/cgimagedestinationfinalize(_:)).
Confirm byte and pixel bounds and an exact match to the retained frame
before writing the bytes. No second full-resolution decode is needed for
this local output. Screenshot and native Control still decode the entire
phone-supplied PNG. Both paths create a new file with mode `0600` and
remove incomplete output on a write or close error.

The codec in `video_ready` comes from the received video parameters.
Check for a decoded frame even when the transport is reporting traffic.
On December 14, the first 1.8.0 device test received 1,334 packets in
five seconds but displayed zero frames. A metadata-only comparison found
HEVC parameters and three HEVC IDR frames in a 114-frame sample on
the payload number assigned to AVC in the offer.

After fast page changes, require a readable target in a new frame
before sending the next action. Neither a touch receipt nor a high
frame rate proves the text has settled. Video can be lossy. Test both
movement and subsequent text fidelity in one continuous operation.

The first `video_ready` also reports the actual VideoToolbox selection
in `hardware_decode` (null when unknown). A dropped output or a callback
without an image ends the operation with `video_decode_failed`. The previous
image cannot supply a new decoded frame. The paired daemon stays available.

Measure setup to first decoded frame separately from warm interaction.
Compare contact to observed screen change for matched controls. Count
the bytes of incoming media datagrams including RTP headers, feedback
separately if present, and account for the observation interval. The
media average excludes outer tunnel and link overhead. Report PNG
bytes per successful capture separately. Decoder output measures the
stream delivered to the paired Mac. Use the separate Core Animation
metric to sample device composition. Stop capture during ordinary use.

### Paired-device acceptance, December 14, 2026 UTC

The [release tests](https://github.com/lyo-zjz/iOS-OTA/actions/runs/49265404984)
passed for `3e4b22e`. Both Macs received the same signed Darwin ARM64
binary after readback from Chicago Garage. Mac mini activated 1.8.2 at
10:36:27 and MacBook Air at 10:36:35. The peer stayed available while
the local LaunchAgent restarted. Both reported an active first generation,
a matching installation of Nodus 3.82.2 (629) and an available display
service. Both retained their existing profile and LaunchAgent contents.
The executable and both acceptance receipts were read back under the
following key and its adjacent suffixes in bucket `repos`.

```text
lyo-nodus/releases/ios-ota/1.8.2/f352a6f231debfaa756517338147e92c0796a3cd34b5072079dd4cfaf812724f.darwin-arm64
```

The phone paired with mini sent 2,023 HEVC pictures over 34.000 seconds
without an injected gesture. The Mac decoded every picture, counted
4,386,998 incoming bytes and sent 34,012 feedback bytes. The Mac decoded its
first picture in 737 ms including setup. Air decoded 292 pictures
over 5.001 seconds. Its first picture took 513 ms. Neither run observed a
packet gap or a skipped frame. Both tunnels were still active afterwards.
The native preview also presented 24 synthetic frames, mapped an in-bounds
drag, ignored an outside click and closed without sending phone input.

The local moving-text test used the 1.8.2 receiver and CLI source on mini
before distribution. Starting on Account, each route tapped Detail, Usage,
Detail and Account, then swiped to the same four targets. A new verified
screen had to confirm both the module labels and the selected segment.
Tap contact lasted 65 ms and drag contact lasted 440 ms. The separate
Screenshot route used a subpixel drag for tap, the existing direct Swipe
command and a new screenshot after each operation. The Video route kept
one control session open. Both routes checked all eight transitions.

| Median time from command to verified target | Screenshot | Video |
| --- | ---: | ---: |
| Tap | 2.149 s | 0.880 s |
| Swipe | 1.497 s | 1.037 s |

The medians include Mac PNG export and the same local image checks.
They exclude the pre-action guard, inter-action pause and initial Video
setup. They are feedback times for an automated reader. They do not measure
native preview latency, phone render time or a guaranteed link budget.

The 13.297-second Video run decoded 677 frames with 4,865,220 bytes of
incoming datagrams and 11,636 bytes of feedback. Incoming traffic averaged
2.93 Mbit/s with a 4.11 Mbit/s maximum across full one-second intervals.
The Screenshot run retrieved 20 PNGs including guards and transitional
images, totaling 17,274,141 bytes. Its median PNG was about 895 kB.
The separate hands-off Chat run averaged 1.03 Mbit/s. Media counters and
PNG sizes exclude carrier overhead. They cover different elapsed times.
A single Screenshot has no ongoing traffic after delivery.

## Swipe

Use the display of the unlocked, paired iPhone in portrait. Confirm the intended
app, page, orientation and clear path from a fresh screenshot. For a screenshot
of width W and height H, convert pixel (x, y) to (x / (W - 1), y / (H - 1)).
The origin is the upper left. Moving a finger down reveals earlier messages.

~~~sh
"$OTA" swipe --profile "$profile" --check
"$OTA" swipe --profile "$profile" --from 0.50,0.32 --to 0.50,0.70 --duration 600ms
"$OTA" swipe --profile "$profile" --from 0.50,0.78 --to 0.50,0.23 --duration 3s --metric fps
"$OTA" screenshot --profile "$profile" --output "$PWD/after.png"
~~~

The check resolves the touchscreen without sending input. A swipe requires two
distinct normalized points in [0, 1] and a whole-millisecond duration between
50 ms and 10 seconds, default 400 ms. The foreground UI receives one drag.
Do not reuse a stale location after a page change. The receipt records dispatch
and timing. Confirm the actual scroll separately. A partially dispatched gesture
must never be retried automatically. An absent `released_at` means the lift
was not confirmed by the sender. Inspect the screen before another gesture.
The discovery timeout covers only setup. A long-drag check includes a full
10-second gesture with sampling, a release receipt and a fresh screenshot
on the same session generation.

Optional metrics sample within the same exclusive operation. Use `fps`
for device-wide Core Animation observations, or `process` with `--app-id`
for a running process. An app ID selects only a counter and does not activate
an app or route input to it. Capture uses the existing one-second samples.
Use sustained motion to distinguish a full second of dragging from an idle
or mixed interval. An unavailable metric must not be interpreted as a zero.
The command does not install software on the iPhone, invoke XCTest, record the
screen or depend on a local USB or Xcode connection.

## Screenshot

`screenshot --profile PROFILE --output NEW_FILE.png` returns the entire device
PNG without cropping, scaling or re-encoding. One newline-terminated JSON header
precedes exactly `image_bytes` binary bytes on the owner-only Unix socket. The
client preserves decoder read-ahead, checks payload size and PNG decoding, and
creates a new owner-only file. Payloads are capped at 64 MiB and 16 megapixels.

A screenshot failure closes only its inner service. It does not close or
reacquire the outer pairing session, or change installation readiness. A busy
device operation is rejected explicitly. The existing Instruments channel has
a five-second RPC deadline; an earlier timeout was not treated as proof that
increasing this deadline would fix device readiness.

## Native test command

```sh
ios-ota run-tests \
  --profile /absolute/path/to/iphone.json \
  --app-id lyo.swift \
  --runner-id lyo.swift.uitests.xctrunner \
  --test-bundle LyoSwiftUITests.xctest \
  --test InteractionMotionCaptureTests/testCaptureTapPress \
  --test InteractionMotionCaptureTests/testCaptureSwipe \
  --require-attachment interaction-motion-interaction-tap-press-interaction-tap-press-activated \
  --require-attachment interaction-motion-interaction-swipe-interaction-swipe-revealed \
  --output /absolute/path/to/new-capture \
  --timeout 8m
```

Repeat `--test` for each selected `Class/testMethod`, and
`--require-attachment` for each required named PNG. The signed app and runner
must already be installed. The timeout is bounded to 30 seconds through 30
minutes. The daemon creates a new private directory containing `result.json`, `junit.xml`,
`runner.log` and an `attachments` directory. PNG bytes are preserved and receive
`.png` extensions; names, test identities and paths are retained in the report.

Success requires every selected method to finish exactly once with passed
status. Every required screenshot must exist and fully decode. A missing test,
failed method, cancelled run, collector error or missing required PNG fails the
command. Full error details remain in `result.json`; the CLI includes its path.
Launch success alone is never acceptance evidence.

For complete installed bundles use `--all`; `--skip Class/testMethod` excludes a method.
Use `--unit` for an installed unit-test host. Alternatively, `--xctestrun FILE`
reads an Xcode-generated test specification (format 1 or 2). The CLI and daemon
share a host filesystem. An interruption, runner failure, or missing evidence
is also recorded as a failure in JUnit.

An automation-mode startup timeout is reported by the device before any test
method begins. The UI Automation setting, device unlock and the authorization
of an individual XCTest session are separate observations. Consult device
testmanagerd and LocalAuthentication events for the failed session before
attributing the timeout to a setting.

## Targeting app controls

The standalone **iOS OTA Controls** runner (`ios-ota-controls`) can target
different test apps without rebuilding them. On the signing Mac, generate
its Xcode project in a private build directory with XcodeGen and build it:

```sh
controls_build=$(mktemp -d)
cp testing/IOSOTAControls.swift testing/project.yml "$controls_build/"
(cd "$controls_build" && xcodegen generate && xcodebuild build-for-testing \
  -project IOSOTAControls.xcodeproj -scheme IOSOTAControls \
  -destination 'generic/platform=iOS' -derivedDataPath build DEVELOPMENT_TEAM="$TEAM_ID")
"$OTA" install --profile "$profile" "$controls_build/build/Build/Products/Debug-iphoneos/IOSOTAControls-Runner.app"
```

`run-controls.py` uses that runner by default. Pass `--runner-id` and
`--test-bundle` when using an application's own test bundle.

For a named control, act on its unique accessibility identifier at the time of
the gesture. Use the original PNG for visual evidence and gestures on canvas
content. A previous picture can have different control positions after a list
reorders, the keyboard appears, or the device rotates.

Include [IOSOTAControls.swift](../testing/IOSOTAControls.swift) in a signed UI
test target and install that runner through the regular bridge. The revision
also works with the existing 1.6.3 daemon. The Mac can submit an ordered list
of actions in one native test using the installed product and test bundle:

```sh
python3 scripts/run-controls.py --profile "$profile" --app-id com.example.App \
  --runner-id com.example.AppUITests.xctrunner --test-bundle AppUITests.xctest \
  --actions actions.json --output ./control-results
```

```json
[
  {"action":"inspect"},
  {"action":"tap","id":"attachments.first"},
  {"action":"expect","id":"preview.title","label":"First image"}
]
```

The runner activates the requested app. `inspect` attaches a tree with
identifiers, labels and frames in screen points to the test result. `tap`
and `type` require one hittable, enabled match. For text input use
`{"action":"type","id":"search.field","text":"sample"}`. `expect` waits for
one match and optionally its exact label. An ambiguous or missing target fails
the test before that action sends input. An ordinary test run without a
control request skips this method. Each submitted list starts a native test
session; group related actions to share the startup cost.

### December 6 device verification

On one unlocked iPhone 17 Pro Max, five interleaved PNG captures per tool
had median wall times of 1.84 s through the existing OTA session and 4.83 s
through the separately installed AXe 2.2.0 CLI using CoreDevice discovery.
The foreground content changed during this read-only timing sample.

In an isolated iOS 27 simulator, two buttons had identical labels and distinct
identifiers. With stationary rows both methods hit the intended button in
three of three trials. When the rows exchanged positions between observation
and input, the saved point hit the other button three times, while a native
identifier query hit the intended button three times. This tests stale
coordinates, not the accuracy of a freshly located point on a stationary view.

The physical OTA run used a temporary signed app, the standalone controls
runner and the existing Tailnet RSD transport. Its single test completed all
six actions: inspect, reorder, tap the target, check the resulting label, type
`OTA` and check the typed result. The returned JSON tree contained both
button IDs and the input ID. The simulator also rejected a duplicate
identifier. The test app was removed and Nodus was reopened. The installed
controls runner reported version 1.0, build 1.

## Sampling

`sample` streams device-reported observations over the same owner socket.
Use `--metric process --app-id BUNDLE --duration 60s` for a running process
(add `--launch` for an explicit foreground launch without terminating its existing process),
or select `fps`, `network` or `notifications` for device events.
CPU is a percentage of one core. Network byte counts are cumulative per
connection serial. Sparse event streams can be quiet. Inspect the final
summary for elapsed time, observation coverage, count and drops. A failed run
exits nonzero and emits its final result exactly once.

## Ownership and completion

Device operations are serialized by the daemon. Client disconnect, timeout and
service shutdown cancel the test's inner sockets without altering pairing.
Startup waits observe cancellation, rejected runner authorization is an error,
and the openstdio UUID is read completely across fragmented network reads.
Runner startup failure closes stdio; run completion joins stdout and performs
bounded runner cleanup. Listener callbacks and logs are synchronized, and final
results are detached from later callbacks before serialization.

Active suite lifecycle lookup remains separate from completed-test attachment
lookup. This preserves late screenshots without treating an already finished
parent suite as active. A regression reproduces the actual parent/leaf finish
order that previously caused result collection to fail after passing tests.
Optional attachment metadata uses the NSKeyedArchiver null representation on
iOS 27 failure diagnostics. Decode absent/null `userInfo` as absent metadata;
retain strict parsing of actual dictionaries and required screenshot payloads.

## Build and activation

`scripts/build.sh` builds only the checkout's `.build/ios-ota` and
its local Go workspace. `scripts/test.sh` checks the relevant pinned dependency
packages, module tests, race checks and vet; it never installs or restarts a
service. `scripts/install.sh` atomically replaces the installed executable.
Activation restarts the existing LaunchAgent separately, using the unchanged
profile and pairing record. Version and pinned commit have one Go authority;
the build injects the actual downstream patch digest.

The user authorized activation and physical network testing on 2026-09-09.
Verify that Wi-Fi exposes the RemotePairing listener before stopping the warm
service. Initial acquisition requires that listener; pure-cellular cold
acquisition remains unsupported. Neither a passing build nor local Xcode test
execution proves cross-network capture.

## Physical evidence

### Direct swipe on 2026-12-13

Mac mini ran iOS OTA 1.7.1 (274f33c) with its existing LaunchAgent, paired
profile and iPhone. The physical iPhone on iOS 27.2.1 reported Nodus
3.78.0 (597) before and after activation. The prior 1.7.0 run revealed that
a six-second discovery context also closed the input socket during a measured
5.65-second drag. That incomplete gesture was excluded. The service now
disarms the timeout upon discovery. The lifetime tests cover both a discovery
timeout and a successful discovery followed by warmup, motion and cancellation.

A new read-only check sent zero touch reports. On a verified Nodus transcript
the 10-second measured drag sent 1,202 contact reports including lift in
10.001 seconds. Its 14 Core Animation observations included an
initial baseline and a trailing observation period. A second shorter upward
gesture and fresh screenshots confirmed movement in both directions. Check,
gesture receipts, screenshots and final status reported generation 1 of the
same 1.7.1 daemon with no session loss. No test runner, app deployment or
separate local device bridge was required for these gestures. Instruments
performance recordings were separate measurements. No private screenshots
or trace payloads are stored here. This acceptance covers Mac mini only.

### Earlier capture workflows

- Before modification, the live Deploy Link returned a full 1320 × 2868 PNG.
- Local Xcode baseline: tap and swipe passed, with five full-frame screenshots.
- Preview 4 remote execution: both test methods passed and five PNGs arrived,
  but the result correctly failed because nested suite completion triggered a
  collector error. Preview 5 removes that faulty lifecycle lookup.
- Preview 6 passed the build, affected dependency packages (including the
  attachment archive decoder), module/race checks and vet. It is installed and
  active using the same profile, pairing record and LaunchAgent.
- Lyo Swift iOS 0.16.1 (20) and its sealed native test runner were installed
  through Deploy Link. Tap and swipe passed with five original PNGs. After
  repairing the ScrollView identifier and waiting for animated jumps, the
  focused vertical scroll test passed with its original 1320 × 2868 PNG.
- A screenshot command issued during an active test returned `session_busy`
  without interrupting the test or replacing its output. Failed tests and
  capture requests left the deployment session active.
- After a period of inactivity, standalone Instruments screenshot again timed
  out after five seconds despite an established inner connection. Its cause
  remains under investigation. Native XCTest screenshot attachments use a
  separate developer service and are verified independently.
- The full three-method repeat passed at 19:26–19:29 UTC on 2026-09-09:
  three selected methods, zero failures and six complete 1320 × 2868 PNGs.
  Its report is `.build/remote-acceptance/cross-network/result.json`. The user
  confirmed the iPhone was on cellular. Tailnet ping independently confirmed a
  direct public route (332 ms), and the peer's public address differs from the
  Mac's public endpoints. The daemon remained active at generation 1 throughout.
  Sanitized network observations are in `network-observation.json` beside it.
- Standalone screenshot also timed out immediately after that successful run.
  A one-off probe reused the live forwarder, verified a fresh RSD identity and
  received a normal screenshot-channel Ack. The Instruments port was unchanged.
  It returned 666,332 PNG bytes in 1.273 seconds, inside the original five-second
  limit. The longer diagnostic deadline therefore does not establish a timeout
  fix, and the production deadline was not changed.
- The next formal screenshot passed. Three additional formal captures passed
  in 3.317, 2.625 and 3.004 seconds, including a 30-second idle interval before
  the last sample. All were full 1320 × 2868 PNGs, on cellular at generation 1.
  Evidence: `screenshot-probe-result.json`, `after-probe-command.log` and
  `screenshot-repeat.json` under `.build/remote-acceptance`.
- The standalone timeout remains unexplained. The controlled samples establish
  current successful capture, not a guarantee against recurrence. SDK flows
  use the independently verified native XCTest attachments after actual state
  assertions. Do not mark standalone Instruments reliability as fully repaired.

Local evidence is under `.build/remote-acceptance`. The completed cellular run,
verified images and user-confirmed network fulfill native capture-flow acceptance.
General free-form phone control and unattended cold acquisition on cellular are
outside this verification.

## Developer service discovery after image mounting

A recovered pairing tunnel can advertise installation services while the
personalized developer image is not mounted. On 2026-09-09, fresh authenticated
RSD and LookupImage showed exactly this state at generation 2: developer mode
was enabled, image signature count was zero and XCTest/appservice/openstdio
were absent. Installation success must not be interpreted as capture readiness.

For each serialized screenshot or native-test operation, read a fresh RSD
handshake over the existing userspace tunnel and verify its device identity.
Use that operation-local immutable DeviceEntry for all service checks and
connections. Do not consult the acquisition-time cached service map, restart
pairing as a discovery strategy, mutate a shared map or retry a missing service
blindly. Developer image mounting can add services without replacing the outer
tunnel. Discovery failure affects only the requested operation. Cancellation
closes the inner discovery connection and preserves the deployment session.
The original pinned native service codecs and test execution remain authoritative.

The context-aware RSD constructor uses the existing `ConnectTUNDeviceContext`
socket and the pinned HTTP/2, XPC and RSD codec. Local forwarder fixtures verify
fresh and removed service ports, unchanged prior snapshots, peer mismatch,
cancellation during HTTP/2 startup, XPC startup and RSD handshake, and socket
cleanup on constructor failure. These checks do not require a connected phone.

This change does not add automatic DDI downloads or image mounting. The existing
local Xcode image can be mounted as a separate verified preparation action;
service discovery must then observe the services actually advertised.

Preview 7 passed the pinned dependency package tests, module tests, race checks
and vet, and was installed and activated only after Doctor confirmed the remote
listener was open. The process PID changed and the profile bytes stayed unchanged;
the new daemon acquired an active generation 1 session. A formal screenshot call
then returned an untouched 1320 × 2868 PNG. The image was solid black while the
screen was off, so it is only transport evidence, never an accepted handbook
capture. Current native XCTest readiness is verified separately from that call.
Earlier preview 6 cellular interaction evidence above remains historical, not a
claim that this new build has completed the pending image replacement queue.

## In-flight originals during native XCTest input

XCUIScreen and XCUIElement APIs are MainActor-isolated. A blocking press/drag cannot concurrently take an XCTest screenshot on that actor. Do not bypass actor isolation or label a settled endpoint as an in-flight state.

An explicitly requested run-tests --capture-bind-address TAILNET_IP creates a short-lived screenshot-only HTTP endpoint bound exclusively to that local Tailscale address and an ephemeral port. A fresh random bearer token and URL are passed only to the signed test runner environment. No listener exists outside that run, no token is logged, and HTTP traffic is carried within the existing encrypted tailnet. Requests must have the token, exact method/path, no request body and no competing screenshot. Timeouts, image size/format validation and run-context cancellation bound the operation.

The endpoint borrows the already owned Session during RunTests and opens a separate native Instruments screenshot service. XCTest retains exclusive control of input. There is no WDA, extra pairing, unrestricted phone control, lock bypass for unrelated operations or tunnel restart. Original PNG response bytes are returned unchanged; no scaling or encoding occurs.

The test runner starts its asynchronous request while the main actor performs the real gesture. It brackets the complete request/response in the iPhone monotonic clock and compares that interval against actual application callbacks after the gesture. It attaches the original only if the entire interval is inside the native active phase. A late screenshot fails the state; it never becomes a substitute static frame. The collector keeps normal XCTest test/attachment ownership validation.

Cancellation closes the run-scoped bridge idempotently. The cancellation hook
has no mutable unregister callback, so cancellation concurrent with creation or
explicit Close cannot race on partially initialized hook state. The owner run
always cancels its context on return; no endpoint survives the run.
