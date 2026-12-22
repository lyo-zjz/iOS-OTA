# iOS OTA Architecture

Document revision: `2.22.2`

Revised: `2026-12-22`

## Control

### Control 2.26.1 capture

The Mac client selects the native request for ordinary Live. The existing
native input owner opens one Instruments screenshot reader on demand.
The client serializes screen requests and gesture receipts on that lease,
pauses sampling during held input and checks the latest image before
dispatch. A capture failure cannot authorize input or trigger screen
sharing. Bound retained images to the current sample and in-flight reads.
Reuse Live recognition, focus, feedback and revision checks. Report
the picture source separately from the interaction mode. The explicit
stream uses the existing display transport. Preserve compatible running
daemons and active pairing sessions.

Control 2.26.1 timestamps received screenshots after transport. An
Instruments read can take longer than a frame's permitted age on cellular.
Keep the age limit for the current picture and compare it with the exact
evidence acquired before waiting for the input slot. A sampler waiting on
the device cannot extend an earlier read's authority. Coalesce requests
and space idle reads from completion to bound cellular traffic.

On December 22 both paired Macs installed client 2.26.1. Mac mini
kept daemon 2.23.0 at generation 4. MacBook Air kept daemon 2.19.1
at generation 8. Both reported the active wireless connection, the
installed Nodus 3.143.3 (766) and the Control services. Live on Mac mini
reported `capture: "screenshots"`, two decoded PNG frames, two settled
readings, zero recognition failures and no video receiver. Control ended
without an input gesture. The tests exercised changed pixels, invalid
PNGs, a transfer longer than the image age limit, held input and stop.
The device check did not start a microphone recording.

### Control 2.25.0 navigation

The paired Mac accepts a bounded path of visible page names as one
`navigate` goal in Live Local Execution. It can also accept the same path
as a stream of linked JSON-RPC requests. The first complete request can
execute while the planner is still producing the next one. The client
does not call a model, store a route on the phone or dispatch raw input
batches. The daemon, phone transport and existing gesture timing are unchanged.

On a Local Execution tap, the first changed frame received after its
acknowledged release can start one recognition pass immediately. The
full quiet interval and a check of current pixels still gate publication.
If the screen keeps moving, discard the early result. The first attempt
does not impose the moving-preview cooldown on the final settled read.
Swipes retain their additional stability check. No input is speculative.

Each input requires a unique usable row below the current heading. After
release, a newer settled screen must show that label above the former
row as a heading in the top quarter. The old heading must have left its
position. No speculative input is permitted. A highlight alone cannot advance
navigation. Only the current display generation and full-screen focus qualify.

The next decision uses the verified observation directly. Local goals can
reuse a previously checked image for their final dispatch check or text
feedback while its frame, time, size, generation, focus, freshness and
settled revision remain current. New pixels require the normal visual check.
Never reuse a sender report as evidence of a transition.

Each successful nonterminal segment binds the next request to its ID,
verified revision, visited page names and original deadline. One intervening
request breaks the chain. Malformed input, stale context, timeout, cancellation
and lost receipts cannot advance it. The client emits at most one final view
for a successful path. It reports verified transitions separately from taps
so a failed step cannot hide a partial execution. The [agent skill](../skills/ios-ota/SKILL.md)
limits this mode to authorized navigation.


#### Six-page comparison and delivery

On 2026-12-21 both Macs ran the [menu fixture](control.md#measure-the-navigation-loop)
six times per mode, alternating test order. Each trial enters the same six
pages, with alternating target positions. Six independent 2.24.0 `open`
goals serve as the baseline. The 2.25.0 client used either one `navigate`
request or six linked decisions. In the stream each later decision arrived
during the preceding tap. All 36 trials reached the final page.

| Median elapsed milliseconds | Individual | Batch | Stream |
| --- | ---: | ---: | ---: |
| Mac mini | 1806.45 | 1511.65 | 1543.85 |
| MacBook Air | 1324.45 | 1069.20 | 1075.05 |

Each mode issued six verified taps. The batch reduced command requests and
returned full views from six to one. Streaming kept six requests and returned
one full view. Batch reply bytes fell about 83% on each host, excluding
media, transport framing and setup. The measured time savings for batching
were 16.3% and 19.3%. The fixture includes 65 ms per simulated tap, hardware
HEVC decoding, recognition and verification. It excludes the initial view,
worker startup, real phone and network delays, and model inference. A cold
Mac mini run exceeded the original ten-second test listener deadline.
The fixture now permits the worker's full preparation period before timing.

For an estimate with one equally expensive planner decision per request,
add six decision intervals to the individual result and one to the batch
result. At one second per decision this projects about 68% and 72% less
time. Actual planning cost, animation, changes of course and failed
postconditions require separate measurement.

[Source 85ab350](https://github.com/lyo-zjz/iOS-OTA/commit/85ab350f9822818cdba5952d538c0a58d03fc786)
passed [CI](https://github.com/lyo-zjz/iOS-OTA/actions/runs/50800956737),
local tests, race detection, vet, 30 and 60 fps media, worker recovery
and an independent build from the Git archive. Chicago Garage returned
the same signed 11,752,864-byte binary at SHA-256
`f32f74b5e9151cf2824a411b8cc461c94b3e7ab23bee8e8249c178cf04d90750`.
Both Macs installed the 2.25.0 client and retained the existing Mac mini
2.23.0 and Air 2.19.1 daemon sessions. Both passed app readback and service
checks. Codex and Claude discovered the updated skill on both Macs and
the managed Gemini profile discovered it on Mac mini. No model turn or
physical phone gesture was used to test this release.

### Control 2.24.0 observation and verification

The Mac client can reduce time spent waiting for verified results without a
new daemon command, a phone installation or any change to the stream codec.
All input still uses the existing exclusive lease and a single dispatch.

* Native accepts `--feedback tree`. A successful native expectation returns
  the unique matching element as evidence and the full control tree from
  that same observation. It needs no second request to plan the next step.
  Future named actions still resolve against the current foreground app.
  Read the tree on demand. Request an image separately only when necessary.
* Live feedback and Local Execution can start recognition while the display
  finishes settling. Publish only after the full quiet interval and a check
  of the newest pixels, generation and focus. A change during recognition
  invalidates that work. Keep one worker and the existing motion preview
  budget. Unverified swipes keep the additional settling check.
* The [iOS OTA skill](../skills/ios-ota/SKILL.md) teaches the same protocol to
  Codex, Claude and Gemini on a paired Mac. It does not own credentials,
  start a provider session, or grant the agent permission to operate a phone.

### Control paths and measurements, 2026-12-21

| Stage | iOS OTA Live with feedback | iOS OTA Native | Stardive on iPhone |
| --- | --- | --- | --- |
| Acquisition | DisplayService streams the screen | Remote accessibility reads the foreground tree. A separate request takes a PNG | An iCTRL UI test runner returns visible elements and optionally a JPEG |
| Media | Phone negotiates HEVC or H.264. VideoToolbox decodes on Mac | No video decoder. Mac Vision can inspect an individual picture | The action loop can request the tree and image concurrently. Its observation does not need a video subscription |
| Transport | Paired tunnel carries media and HID | Same paired tunnel, with the inspector and still reader reused inside the command loop | Loopback for local control. Remote speech and model requests still have their own latency |
| Decisions | Current revision, recognized text or native selector. Local Execution can handle a bounded goal | Resolve each named target on a fresh tree | The phone can request actions from partial speech and consume streamed action lines |
| Dispatch | Universal HID | Universal HID | XCTest input, with some stable-layout taps grouped |
| Evidence | New settled picture after release, explicit expectation for verification | A successful native expectation can return the very tree that proved it | Observe again when the previous screen is no longer trustworthy |

See the [Stardive reader](https://github.com/DanielOu1208/stardive/blob/9b6167355567ea8e61b223c3ab4e98c788dea256/Core/RunnerClient/Sources/RunnerClient/RunnerClient%2BPhoneControl.swift),
[agent loop](https://github.com/DanielOu1208/stardive/blob/9b6167355567ea8e61b223c3ab4e98c788dea256/Core/AgentLoop/Sources/AgentLoop/AgentLoop.swift)
and [tap changes](https://github.com/DanielOu1208/stardive/blob/9b6167355567ea8e61b223c3ab4e98c788dea256/vendor/VENDORED.md).
The optional [iCTRL stream](https://github.com/OpenMinis/iCTRL/blob/bd053710b614963fe9dfd50862b596ec791bc7f6/iCTRLUITests/VideoStreamer.swift)
repeatedly captures images and uses VideoToolbox to **encode** H.264.
Stardive and iCTRL were inspected at source level. There was no timed
head-to-head phone run.

#### Decode cost

A Mac mini ran the same synthetic portrait list through the production
`video_decode` function. The fixture generated 1,440 frames at 1,328 × 2,896
and 60 fps per codec with a 5 Mbit/s target and no frame reordering. For
the H.264 variant the encoder and parameter-set reader used H.264 instead
of HEVC. Three passes per codec alternated order. Each opened a new decoder
and confirmed hardware acceleration. The warm samples exclude the first
frame of each pass. The timer brackets only synchronous decode.

| Codec | First frame median | Warm median | Warm p95 | Warm samples |
| --- | ---: | ---: | ---: | ---: |
| HEVC | 64.64 ms | 1.40 ms | 1.61 ms | 4,317 |
| H.264 | 60.92 ms | 1.43 ms | 1.81 ms | 4,317 |

#### End of observation and action verification

The 30 fps synthetic `checkLocalExecutionVideo` scene ran in four blocks
of nine trials, ordered old, new, new, old. Each trial used real decoding
and text recognition. The initial timer starts after the list frames are
available and ends with the first usable feedback. The goal timer starts
with the open request and includes a simulated swipe, a tap and confirmation
of the destination. Neither timer includes network, model decisions or
actual phone animation time.

| Median of 18 trials per client | 2.23.0 | 2.24.0 |
| --- | ---: | ---: |
| Initial feedback | 237 ms | 103 ms |
| Open and verify | 896 ms | 743.5 ms |

A separate 60 fps motion test found 35 of 35 passing labels. An isolated
native protocol check verified exactly one preflight tree, one tap and one
verification tree, with a changed target rejected on the next request.
No extra read was required to supply the successful action's tree.

On a paired iPhone the initial read attempt returned `tree_refused`.
A later read-only Native session opened in 239 ms. Two 66-element reads
took 698 and 887 ms. A third returned `tree_incomplete` after 492 ms.
The client stopped without input. These observations show the cost and
variability of the remote tree. They establish neither a phone speedup
nor microphone coexistence. Measure foreground checks, snapshot transfer
and device response separately before changing that path.

#### Delivery

[Source 905cf7d](https://github.com/lyo-zjz/iOS-OTA/commit/905cf7d9f9957ea0a96045dd3b73421e97ac44fe)
passed [CI](https://github.com/lyo-zjz/iOS-OTA/actions/runs/50796713523),
local tests, race detection, vet, 30 and 60 fps media and worker recovery.
Chicago Garage returned the signed 11,736,432-byte Darwin arm64 artifact
at SHA-256 `87f54ff9c8546e2f4693b8168242a91afcbb102b19c14466c271a489058f8e21`.
Both Macs verified the delivered client, services and installed app readback.
The active Mac mini 2.23.0 and MacBook Air 2.19.1 daemons kept their sessions.
The Control wire format was unchanged.

The [skill](../skills/ios-ota/SKILL.md) was installed in the user Agent Skills
and Claude skill directories on both Macs. The managed Gemini profile on
Mac mini also required its own configuration skills directory. Codex and
Claude listed the skill on both Macs and Gemini listed it on Mac mini.
These checks read native inventories without starting a model turn.

### Earlier control revisions

Control 2.22.0 exposes Live, Native and Local Execution. Local Execution
(`local-execution`) runs in the existing Go Control client on the paired Mac.
It shares the live decoder, OCR worker, exclusive input lease and authenticated
transport. The phone and daemon need no new service. The client owns one
goal at a time and keeps the latest validated reading, bounded progress
metadata and the final view. There is no external planner process, persistent
frame history or new network listener.

Reuse strings that already have normalized whitespace in Live, Native
and Local Execution. List geometry needs only a label, vertical centre and
height per visible item. Stop on repeated row sequences even if OCR changes
their case. Check a release against the start of its own dispatch before
admitting it as evidence. Ignore changes confined to the status bar when
entering a goal, while still requiring an unchanged heading and content.

Use the last delivered revision to bind a goal. Recheck the page heading and
list on a current picture. Derive each vertical gesture from the visible rows.
An explicit open also requires a unique target and a distinct postcondition.
An adjustment requires an exact signed integer after a label and a one-unit
transition in the requested direction after every tap. Neither input lists
nor a count of blind taps are accepted. Compare fresh settled observations
after release, on the original display generation. An acknowledgement by
itself never advances a goal. Bound time and work, reject duplicate targets
and stop when progress, context, or ownership becomes uncertain. An interrupted
receipt cannot be reused by another action. See [Local Execution](control.md#local-execution)
for the client contract.

The optional [interactive simulator check](control.md#interactive-simulator-check)
is compiled in the test target only. A CoreSimulator identifier and the
single portrait display bind the input session and the raw pixel stream.
Use the active IOSurface dimensions, stride and allocation length. Remove
padding before passing frames to the synthetic fixture's HEVC writer. Send
length-prefixed access units and one receipt per gesture through an
ephemeral fixture socket. Test builds never discover a physical device or
replace the installed service. A simulator launch goes to the selected
CoreSimulator UUID through `simctl`. Its result supports a visual check.
The production binary has no AXe dependency.

Control 2.21.0 can revalidate a visual text tap by heading. Compare
the last delivered view to the latest recognized view in the same
generation, orientation and focus. Both labels must stay unique, in
order, geometrically stable and locally unchanged. Use the newest
revision for the final decoder check. Expire the last delivery on
dispatch. Do not weaken revision checks on coordinate or native input.
Clear page-specific focus on launch. When a visual expectation needs
the previous page, wait for a current full reading before issuing one
launch. A successful observation clears the provisional failure reason.

Control 2.21.1 accepts two non-overlapping rectangles for the heading
and the control area in live feedback. A navigation icon may sit beside
the title or above a large heading. The latest image remains intact. Track recognition
and freshness within those regions independently of the rest of the page.
Bind every focused touch to the unique anchor and current in-bounds target.
Reset recognition and expire the old revision when focus changes. Never
use a preview without a revision as input evidence. The ordinary tracking
mode and daemon are unchanged.

Control 2.20.0 keeps phone keyboard entry in the live client. Feedback
sessions reject external keyboard and pasteboard attachment. Keep only
the last delivered observation for a keyboard decision. Its grid, labels
and revision expire with this client. Inspect current keys and a unique
visible anchor above them before touching the display. A narrow insertion
point can blink between decisions. Restrict revalidation to the keyboard,
the same generation and geometry and an otherwise matching screen.
Taps without an anchor, drags and other input retain the strict revision check.

Use the existing digitizer channel. During one spelling, a coalesced
frame signal lets the client check the latest decoded luma grid after
each release. Sample the editor and prediction strip at a higher
horizontal resolution to separate narrow letters from a blinking caret.
Keep these samples local to one spelling and discard them on return.
Pause redundant recognition of intermediate letters.
Require an edit directly above the keys and preserve the heading, focus,
key geometry and session. A caret blink, key highlight or sender report
alone cannot advance input. Resume recognition for a word boundary or
the final view. Pinyin selection requires an exact, unique visible
candidate. Never infer a candidate from its rank. For multiple words,
verify the committed draft suffix before starting the next spelling.
Measure receipts, observation and final feedback separately. Stop on an
unconfirmed step or target change. Report partial progress without replay.
Text entry cannot submit. No new daemon call or app-specific flow is involved.
A visual launch expectation checks a unique screen label
while native launch validation also identifies the foreground process.

Version 2.0.0 adds [Control](control.md). A local client uses the same
owner socket, exclusive device lease, authenticated session and bounded
media path as Video. Recognition and result checks live on the Mac.
A new verified session gets a new opaque ID. Keep the outer transport
independent of the client, service failures, clipboard and media lifetimes.
Check endpoint availability and authenticated RSD separately. Do not assume
that the presence of a particular VPN executable establishes connectivity.

Control 2.13.0 adds [live observation](control.md#live-observation).
Decode the original HEVC or H.264 access units once on the Mac. Request
VideoToolbox hardware acceleration and query the actual decoder.
Isolate live recognition in one child of the Control client.
Use the same executable, private anonymous pipes and one bounded luminance
band per request. Pass no profile, pairing, control socket or input commands
to the child. Never expose an OCR service. Prepare both resolutions with a
synthetic bilingual image before requesting the display lease.

Control 2.18.0 supports [agent feedback](control.md#feedback-for-agents)
in the terminal client. A single reader consumes the live feed's bounded
change notifications. Between requests it keeps only the latest recognition
and the decoder's normal retained picture. A requested action still needs
its own validated target and dispatch receipt. Return one later settled
view with the receipt when available. Reject earlier revisions, motion,
expired evidence, generation changes and frames received before release.
An idle sender report cannot prove an action. A failed view lookup cannot
change a sent action into a retryable error.

Use the live pixel check for both text and image views. Encode the retained
sample directly with Core Image, share the browser JPEG encoder and release
the buffer after use. Keep full-resolution PNG export explicit. Never write
feedback to a service log, open a second stream or expose this data over a
new socket. The command loop retains sole ownership of inputs.

This client-only change uses the unchanged 2.17.2 daemon protocol. When
the phone is already on cellular, a verified client can be installed
atomically while the existing daemon owns its warm session. Report both
versions. Defer daemon replacement until an ordinary service start or the
separate activation procedure with a verified listener and a second Mac.

Control 2.18.1 uses the same notifications to wake an outstanding visual
expectation in feedback mode. Keep the normal poll as a ceiling for quiet
screens. On an unverified swipe, require the settled revision to remain
current for one recognition interval before sampling it again. A motion
invalidation retires the candidate. Never pin a pixel buffer while waiting.
Keep the original deadline and dispatch count. Report elapsed request
time separately from the frame timestamp and decision time.

Control 2.17.0 keeps one copy of the latest periodic video receiver report
from the current display generation. Reading statistics requires no extra
stream or round trip. Statistics cannot advance the screen revision or
confirm a quiet image. A synchronous VideoToolbox drop or missing output
fails that decode before any frame number, pixels or input target can advance.

Control 2.17.2 exports a requested video frame from its retained pixel buffer.
Apple Image I/O must successfully finalize the PNG before the client checks
its size and dimensions and writes it once. This path needs no second bitmap
in Go. PNG data supplied by the phone still requires full decoding before
the shared exclusive file writer runs.

Control 2.17.2 loads one PP-OCRv6 Small detector and recognizer per live
worker. Select CPU and Neural Engine when available, or CPU on a host
without an exposed Neural Engine. Report the requested policy and model
identity. Use scoped tensor access and honor the actual strides. Report
failed check stages without including image data or recognition results.
Allow for cold model compilation during preparation before the lease.

The build and worker use the same Core ML device query. With a Neural Engine
the detector retains 640 by 1280 and 640 by 640 inputs, and the recognizer
retains 320 by 48 and 160 by 48 (width by height). Each uses its first
shape. The enumerated pair preserves Neural Engine execution on the tested
Mac while limiting memory reserved for unused inputs. CPU-only builds
fix both the Core ML input description and the MIL function signature to
640 by 640 and 320 by 48 respectively. Leave operations and weights intact.
Compile both packages in staging and publish the complete directory in
one rename or swap.

Fit each luminance band into the selected detector input. Keep its shape
fixed during a scroll. Group connected probability regions, expand
each text line and recognize a 48-by-320 crop. The recognizer produces
40 steps of 120 features. Use Accelerate on the CPU to apply the packaged
classification weights, decode 18,710 classes with greedy CTC and compute
confidence from the probabilities of emitted symbols. Translate line
bounds back to the original screen. Use the same live models for motion
and rest. Report the available languages separately
from on-demand recognition. The passive watch uses that on-demand
language set for full reads when movement settles. Hold the
newest pixel buffer under a short lock. Compare reduced luminance outside
that lock. Estimate vertical displacement between pictures, coalesce changes
and transfer the same retained buffer to the recognition worker when due.
Keep the observation immutable for concurrent notifications. A newer frame
can arrive while computing motion. Verify against it before publishing a
settled result or sending input. Include a
margin for fixed bars in the entering strip. Scale the luminance plane
for previews only, without encoding an intermediate file. Pace moving reads
using accumulated process CPU time with at most 500 ms of spacing from
this budget. Never delay touch for this budget. A static
display needs no repeated recognition. Do not transcode, queue video for
inference, write images, open a network endpoint or send input from this
observer. A slow reader can miss intermediate notifications. Input receipts
remain separate and ordered. Charge recognition CPU to the same budget as
decoding. A failed or timed-out worker invalidates visual evidence. Reap
it and prepare a clean worker for the next observation without reconnecting
to the device, replaying old pixels or changing models. End the child with
the control session even when recognition is blocked.

Control 2.14.0 can follow a single requested text label between recognition
passes. Match a small patch on the existing luminance grid around the
predicted vertical displacement. Compare to the original observation
to avoid accumulating drift. Interpolate the best peak across adjacent
rows and reject competing peaks, low contrast and missing matches.
Recheck a unique low-confidence label once on a later full-resolution band
under the existing request limit before allowing an estimate.
Discard queued predictions when the target changes. A prediction cannot
supply an actionable revision or trigger input.

Only a settled reading bound to the active generation may supply a live
visual target. Invalidate it on motion, expired evidence or recognition
failure. Compare the newest picture again at dispatch. A stale revision
must fail before pressing. Continuing and lifting an existing contact do
not depend on recognition. Stopping must release the control lease without
waiting for a pending recognition request.

Control can also own only the touch and accessibility channels. This
mode sends no display request, opens no media socket and requires no
decoder. The Mac still holds one serialized input lease. Interactive
sessions release input when stopped, even if a media operation failed.

Explicit native still requests lazily open an Instruments screenshot reader
on the same verified transport. The reader belongs to this client. It
closes on cancellation, error or session end. The owner socket carries one
length-delimited PNG per request. The client validates dimensions before
decoding. Recognition runs on the Mac and the daemon never accepts a
path. This request has no display or system audio stream.

Control uses the pinned button and pasteboard encoders, with device
connections bounded by the input session. Keyboard reports remain local
to the verified HID service. Only typed operations cross the owner socket.
Canceling a request releases input and gives a started clipboard transaction
a short cleanup window. No fresh tunnel is opened to complete an action.

Control reuses inner connections within the active input operation.
The owner reads fresh application state before each named action. It
never reuses an old element rectangle. Keyboard registration is bounded
by that same operation. Idle operation has no keyboard or AX traffic.

An optional Control viewer listens on an ephemeral IPv4 loopback port
in the requesting process. An exact Host and Origin and a single-use
random key in the first WebSocket message identify one local tab. Never
send the key in the HTTP path or keep browser-side session state. Only
embedded static resources and a limited set of typed Control requests
are available. One acknowledged image, one outgoing image and one input
can be active. Use the luma plane for the screen-change grid. Scale the
preview independently of the recognition input. Slow inspection must
not pause video decoding. An independent local Vision request can overlap
the input receipt. Never let two requests own the paired service reply slot.
The installer checks live recognition on a static local image before replacing
an executable. Closing the viewer ends the operation and leaves the outer tunnel alone.

Control can alternatively serve one local RFB viewer. A private
temporary directory, restricted Unix socket and macOS peer credentials
scope that connection to the initiating user. Use GoVNC's RFB codec for
bounded protocol parsing and framebuffer updates. No VNC TCP port is
opened. Discard clipboard traffic. Check the last transmitted picture
before input, allow one action in flight and discard unfinished drags.

Only explicit visual Control sessions can add system output. One client
session identifier binds the two media tracks. A second negotiated
tunnel socket receives only AAC-ELD from its own peer, port, payload
type and SSRC. Send receiver reports through silence. Stop both tracks
on cancellation or an interrupted start. The owner's existing local
socket carries bounded, length-delimited audio and video access units.
The CLI decodes audio and plays through a bounded AudioToolbox queue.
Drop old output on congestion. Never log or persist media payloads.

## Video

Version 1.8.0 adds a bounded [Video](remote-capture.md#video) operation.
One local client holds the existing device lease for the operation.
An identity-checked RSD lookup opens CoreDevice DisplayService on the
paired transport. A session-local UDP receiver binds only the negotiated
IPv6 address inside the userspace stack. Accept media only from that
phone. No host media port, second tunnel, public viewer or phone helper
is created. Link Core negotiates the display, and the Mac decodes the
encoded video with VideoToolbox. Keep only bounded decoder state and
the latest image. Video never saves frames automatically or requests sound.

In 1.8.1 the negotiated RTP payload type identifies the track. The
parameter sets carried in the stream identify the codec. Select one
depacketizer from those headers and require random access before
publishing media. On the paired iPhone, payload type 100 carried HEVC
parameter sets and HEVC IDR fragments. A fixed mapping from 100 to AVC
dropped every picture despite continuous packet sequence numbers.

Version 1.8.2 adds a bounded refresh as movement settles. Keep per-frame
receipts and receiver reports. Rate hints alone failed to restore the
text on the paired device, so the receiver requests a clean reference
picture once after a burst. Do not request frames on a quiet connection.
An iOS 27 display that has suspended encoding does not respond to those
requests. Include actual feedback traffic in video counters.

Control distinguishes receipt of a new picture from proof that the
display source is still current. Parse RTCP sender reports on the
negotiated track. Only an advancing clock, exact source packet count
and a completed picture with no partial or discarded frame can confirm
that picture. Never use our own outgoing feedback, audio, a socket
check or a generic keepalive as evidence of the screen. Show new evidence
to the browser without resending a duplicate JPEG or increasing its
frame count. Time out confirmation with the same bounds as new pictures.
A post-action visual check still requires a new picture.

An explicitly interactive client can use Universal HID during the same
operation. Touches remain serialized and bound to that operation and
generation. Frame delivery continues through a drag. The CLI handles
local file output. The daemon accepts only bounded normalized gestures
on this channel. A control EOF, cancellation, timeout or connection loss
ends input, releases a held touch, stops this stream and closes the inner
services. Never recover by replaying a gesture. The outer tunnel retains
its existing independent lifetime. Idle operation opens no media service.

Teardown selects the negotiated remote SSRC for each output belonging
to the client session UUID. When a start is interrupted, ask the device
which streams belong to this operation. Never request a device-wide stop.
Check that the selected session has disappeared. Service errors expose
only the action and a numeric CoreDevice code. A failed request never
logs the device's raw reply.

Scripted and live gestures share one owner for contact position, time,
digitizer reports, lift and reset. For an interactive stroke validate
the initial target, dispatch the down event immediately and accept
only move and up reports until release. Never recheck the original
image during a drag. The display should move. Browser and AppKit
coalesce intermediate positions while a report is in flight, giving
release priority. A ten-second lease bounds an abandoned touch.

Interactive Control and process sampling share the same bounded
CoreDevice application launch. A launch is dispatched only once. A
readiness request matches the returned process identifier with the
foreground owner of a fresh accessibility snapshot, then checks the
expected control. Process identifiers stay within the daemon. No
pre-launch controls or editing tokens are retained across launches.

For keyboard input, use the foreground application's first-responder
identity as the query scope. A sheet can hide siblings in the application
hierarchy. Those nodes cannot be used as selectors. Bind only the ordinary
editor named by the root, validate its visible bounds and require a matching
foreground hit and current editable traits before dispatch. Reject absent,
conflicting, secure, disabled or non-editing fields. No field value is
requested. General control-tree reads still require complete child counts.

### Loss during an operation

A daemon operation binds its cancellation to the current session under
the state mutex. The outer tunnel observer detaches a failed session
and cancels its operation without waiting for the operation mutex.
Cleanup precedes the next authenticated acquisition. An old reply
cannot reactivate a lost session. Installs and removals queued against
an older generation cannot run on a replacement connection. Never replay
device input or automatically resubmit a job. Existing location intent
has its own lifecycle.

Cold acquisition uses cancellable TCP dials. Keep handshake deadlines
through listener creation and clear them on established transports.
A refused endpoint and a network timeout are different observations.
Use a short exponential delay for transport retries, capped at the
configured interval. Pairing failures use the full configured interval.
Only a new authenticated, identity-checked connection advances generation.

## Direct swipe

iOS OTA 1.7.0 adds one owner-socket command, `swipe`. The current Session
refreshes RSD on its authenticated userspace tunnel and selects the touchscreen
from Universal HID's connected services. No pairing material or generic report
interface is exposed. The operation holds the same exclusive lease as a screenshot,
including any requested sampling. It opens only bounded inner services and
returns the session generation. A lost, missing or ambiguous touchscreen fails
closed. Touch reports follow elapsed time with a 120 Hz target. Skip obsolete
intermediate positions when delayed. End the gesture on cancellation whenever
the transport is still usable. Never reconnect to replay input. Control is
local to the paired Mac's owner socket and is absent from the location API.

In 1.7.1 the six-second discovery deadline ends when the touchscreen is
resolved. The underlying service socket lives for the entire operation,
including metric warmup, the full ten-second maximum drag and contact release.
The client or daemon can interrupt the gesture. After cancellation the
transport remains available for at most 250 ms for a final lift. The outer
pairing session remains independent of this lifetime.

## Decision

iOS OTA is one unprivileged, launchd-managed Go daemon on macOS. It owns one
verified RemotePairing control connection, one TLS-PSK data connection, one
userspace RSD topology, and serialized app lifecycle requests for one
configured iPhone. Tailscale supplies stable unicast reachability but is not
pairing, session, installation, or removal authority.

The CLI is a short-lived client. It communicates only through a profile-scoped,
owner-only Unix socket. An explicitly configured location-only HTTPS endpoint
accepts a device-scoped credential on the host Tailnet address. It cannot
install/remove apps, read files, or invoke arbitrary developer services.

## Developer diagnostics

The paired Mac resolves the app's bundle identifier to a running PID on the
same Instruments connection used for process sampling. Only that PID's CPU and
physical footprint leave the collector. The first process reading warms up
the CPU counter; it can already provide memory. Count CPU observations separately.
An idle or suspended app can disappear from subsequent process updates. Missing
rows do not represent zero CPU. The connection owner spans the entire requested
sampling interval; only service negotiation uses the shorter setup timeout. Sysmontap also requires a nonempty system attribute selection
on iOS 27. Request the static physical memory size and discard the system row. FPS, network counters and app state notifications have device
scope. The sampling client receives bounded JSON lines and a final observation
count, first-to-last coverage, elapsed time and dropped-message count. Disconnecting
the client closes the inner service while keeping RemotePairing available.

The test runner accepts explicit methods, a whole installed bundle with optional
exclusions, or a local Xcode-generated test specification. JSON and JUnit retain
the individual case outcomes. Each explicitly selected XCTest method is sent once. On iOS 27 only exclusions
expand to Swift method, container and Objective-C method identifiers. Empty and interrupted runs fail verification.

### November 26 device acceptance

Mac mini activated the Darwin arm64 1.6.2 binary after Chicago Garage readback
and a passing [release test run](https://github.com/lyo-zjz/iOS-OTA/actions/runs/45898305026).
The paired iPhone reported Nodus 3.19.0 (428). A foreground launch and 60-second
process run via the production CLI returned 50 observations including 49 CPU
readings, spanning 50.98 seconds, with zero receiver drops. CPU averaged 35.34%
of one core over the readings; median physical footprint was 210.54 MiB.
The displayed page and energy consumption were not recorded. Independent
five-second subscriptions returned 5 FPS samples, 193 networking events and
58 app-state events.

An Xcode-generated unit test specification completed both fixture methods over
the tunnel. The 1.6.2 device implementation executed exactly one method when
the other was excluded. The device returned an automation-mode enable timeout
for the UI runner, also reproduced by native Xcode on the same phone. Later
locked-device attempts to launch the unit host failed and produced a failing
report. Both disposable fixture apps were uninstalled and their absence
confirmed. Nodus remained installed and the Mini session remained active.

### November 27 UI automation diagnosis and acceptance

The November 26 OTA and native Xcode failures reached the iPhone's test
manager. At 21:21:25 UTC the device required local authentication. Its
privacy service could not construct a Face ID identity for Apple's
`com.apple.testmanagerd`. LocalAuthentication presented the device passcode
screen. The runner timed out 60 seconds later; at 21:23:42 authentication
returned code −4 (canceled). The native Xcode run followed the same sequence,
waiting at 21:27:36, timing out at 21:28:36 and recording system cancellation
at 21:29:17. These events do not establish that the owner disabled any setting.

During the November 27 reproduction the device authenticated in 2.7 seconds.
An independent 1.6.2 bug then ran a single selected Swift XCTest three times
and rejected the result. The individual executions each passed. Version
1.6.3 sends one identifier for an included method and retains all three iOS
27 forms for exclusions. Mac mini activated the Garage readback after the
[release tests](https://github.com/lyo-zjz/iOS-OTA/actions/runs/45937633943).
On the paired iPhone, the explicitly selected method and Xcode-generated
specification each ran once and passed. In each run the native XCTest tapped a
fixture button and verified that its count changed from zero to one. Both
fixtures were removed and the OTA service was confirmed active afterwards.

## Exact App installation identity

An installation is accepted only after InstallationProxy returns the requested
bundle identifier, `CFBundleShortVersionString` and `CFBundleVersion` together.
Read these three fields from the signed App before transfer. Require bounded,
nonempty versions; reject missing or malformed metadata before sending bytes.
Bundle presence alone cannot prove that an update replaced an older build.

The final `installed` response contains `app` with exactly `bundle_identifier`,
`version` and `build`, plus `observed_at` from the completed phone readback.
No local path, signature material or app inventory is included. A mismatched,
missing, duplicate or malformed device record is a failed installation; it
must not increment the successful-install counter or report the requested
version as observed. This receipt proves installed metadata, not App launch,
UI behavior or the byte identity of every installed file.

The owner-only `app-read` command takes one exact bundle identifier and returns
that same three-field object, or null when absent. It reads the current phone
through the existing paired tunnel under the daemon's operation lock; it never
installs, removes, launches or returns other applications. A failed query is
not an absent App. The read has a bounded service deadline and does not alter
the install/uninstall counters. It permits an installer to reconcile a lost
response without blindly repeating a side effect.

The source baseline includes the previously deployed `lyo-proxy-location`
branch through `d318d87`; retain its location ownership and recovery behavior.
This release adds exact readback, not Chicago job arbitration. Central jobs,
durable operation receipts and serialization across two Macs remain a separate
integration boundary. Each Mac retains its own existing pairing and profile.

## Location in iOS OTA 2.23.0

Every daemon runs one location worker. The profile owner's local socket
accepts location status, set and restore even when HTTPS is disabled.
An idle worker opens no Instruments connection. Set requires an active
phone tunnel. Restore cancels intent even during recovery. Returning an
accepted command does not prove that iOS applied it. Read status again
and verify the phone through Core Location. Location responses are scoped
to explicit location requests. Normal status contains no coordinates.

The optional HTTPS endpoint shares that worker. Export a new client
connection from the existing valid certificate and scoped token without
rotating them or restarting the daemon. Only the client document leaves
the host. The server private key stays on the Mac. Start the worker only
after the local control socket is bound, then join it on shutdown.

### Location options and limits

| Path | Scope | Verification |
| --- | --- | --- |
| Local command | One paired development phone. No network API needed. | Wait for the command acknowledgement and check a fresh Core Location reading on the phone. |
| HTTPS | An authenticated client on the private network uses the same worker. | Check the TLS pin, HTTP response, phone tunnel and command phase separately. |
| Bluetooth LE | A peripheral can supply app data via the [Location and Navigation Service](https://www.bluetooth.com/specifications/specs/location-and-navigation-service-1-0-1/). | No public Core Bluetooth API was found for promoting arbitrary packets to a system location provider. |
| GPS accessory | Apple describes supported external sources in [CLLocationSourceInformation](https://developer.apple.com/documentation/corelocation/cllocationsourceinformation/isproducedbyaccessory). [Bad Elf](https://bad-elf.com/pages/airlines-train) describes a hardware simulator bridge. | Check the exact accessory, simulator feed and [OS compatibility](https://bad-elf.com/pages/cleared-to-update) on a physical device. |

For a single app's automated tests consider [Xcode location testing](https://developer.apple.com/documentation/xcode/simulating-location-in-tests).
For device-wide development tests the current daemon reuses the paired
Instruments channel. The phone can identify [software simulation](https://developer.apple.com/documentation/corelocation/cllocationsourceinformation/issimulatedbysoftware).
Different consumers may treat the same signal differently.

A location worker serializes operations on one Mac. It cannot fence a
second independently paired Mac. Keep one writer until restore is confirmed.
Never infer that an unreachable writer has stopped. A future multi-writer
design would require a phone-scoped lease with fencing across hosts.
A bounded simulation duration would also help unattended tests. An
expired target must be cleared before reconnect and must never be reapplied.
Neither distributed ownership nor automatic expiry is part of 2.23.0.

## iOS OTA location extension and naming

The installed Mac service's canonical display name is **Lyo Nodus iOS OTA**,
with technical slug `lyo-nodus-ios-ota`. Its executable, LaunchAgent label,
plist basename and log basenames use that exact slug. The repository remains
`ios-ota`; Link Core retains its upstream identity. The MacBook's separately
persisted pairing name remains **iOS OTA** and its identity is not rotated.
The Mac mini has its own identity with the owner-selected phone pairing name
**iOS OTA Mac Mini**. These are per-host pairing labels, not alternate service
names or executable aliases.

The daemon owns one requested location and one LocationSimulation connection over
its existing paired tunnel. PUT and DELETE return HTTP 202 with the accepted
state immediately; GET remains responsive during service discovery. A single
worker applies the latest request, refreshes an active coordinate every five
seconds and reopens a failed inner service while retaining the requested target.
Tunnel loss marks the target recovering; a replacement authenticated OTA tunnel
reapplies it. The target lasts until explicit Restore or daemon shutdown, not
until the phone HTTP request, foreground session or one refresh ends. Nothing is
persisted across daemon restarts.

The Instruments socket belongs to the retained location driver. Opening uses
a bounded cancellation link which is detached after successful negotiation;
finishing a command never cancels that socket lifetime. Driver Close ends it.
Each worker attempt has one 60-second context covering fresh RSD identity,
Instruments channel negotiation and the command acknowledgement. Link Core
propagates that context through channel creation and method calls, including
connection cancellation; its old implicit five-second channel deadline is not
used for this operation. A failed attempt reports recovering with its failed
stage, never active. A current successful command is required for active/idle;
fresh phone CoreLocation is still required for system verification.

Restore immediately removes the requested target, cancels an obsolete in-flight
set and makes the worker send stop until acknowledged. Revision checks prevent
late replies from resurrecting an older target. Update supersedes the old
coordinate the same way. Only the worker owns and closes the inner connection;
HTTP/state locks never cover network I/O. Shutdown cancels the worker, which makes a bounded best-effort clear. The daemon
joins it before closing the outer tunnel.

The location listener uses TLS 1.3 and only a local Tailnet IPv4 address. A protected
credential file supplies a certificate and a random device-scoped bearer token.
`configure-location` exports URL, certificate SHA-256 and token for App import.
Only GET/PUT/DELETE `/v1/location` are accepted. Credentials and coordinates are
not logged. Existing profile pairing is reused; no new iPhone VPN is created.

`refresh-location --profile ... --output ...` reissues the location certificate
for the profile's current listener IP and exports a new private connection
document. It preserves the existing private key, bearer token, pairing and
profile. Stop the daemon before refreshing, then restart and import the new
document on the phone. Startup rejects a certificate whose IP or validity does
not match the configured listener, instead of presenting an unusable HTTPS
endpoint as ready. Location errors are English. Certificate renewal and an
authenticated state read are separate from a real location set/restore test.

Set acknowledgement, fresh simulated CoreLocation, persistence with another
app foreground, and fresh real location after clear are distinct evidence.
WeChat and Xiaohongshu acceptance must be separately observed. No universal
app acceptance or bypass of simulated-location detection is promised.

The component name is also the runtime identity:

- executable and process: `lyo-nodus-ios-ota`;
- per-user LaunchAgent and plist basename: `lyo-nodus-ios-ota`;
- default runtime root: `~/Library/Application Support/Lyo Nodus iOS OTA/`;
- explicit runtime-root override: `LYO_NODUS_IOS_OTA_RUNTIME_ROOT`;
- local live recognition assets: `control/pp-ocrv6-small/` inside the runtime root;
- installed executable: `~/.local/bin/lyo-nodus-ios-ota`.

The build verifies the [pinned format 2 model pack](https://huggingface.co/MoraxCheng/ohmyshot-ppocrv6-small-coreml/tree/787b19abc12b19a2b3faa3258777a330036ef222)
including the matching character table and projection weights. Compile the packages locally using
`coremlcompiler` and publish the complete resource directory together.
Keep the upstream license and notice with the models. The worker receives
the resource location independently of the phone profile.

Follow the existing Lyo Nodus App Server Override pattern: one ordinary signed
executable, one same-slug plist/Label, and the canonical human name in service
status output and logs. Do not create an app bundle, association wrapper,
second daemon, helper UI or invented LaunchAgent `DisplayName` key. macOS may
show the technical executable name just as it does for Override; do not claim
a separate system display-name override. Installation does not activate the
service. `RunAtLoad` and `KeepAlive` start
the job at bootstrap; no subsequent force-kickstart restarts it a second time.

Activation is a single service release: first verify the installed identity,
current source ownership, no in-progress install/capture/location operation,
and a reachable Wi-Fi RemotePairing listener. Build and test first, unload the
exact old `ios-ota` job, activate `lyo-nodus-ios-ota`, then remove only the
superseded plist and executable after the new job is authenticated. Preserve
profile/socket paths, phone pairing, location certificate/token and the Core
process. An existing explicitly selected runtime/build root may be reused;
do not duplicate its dependency cache merely to rename a service. No old-name
alias or compatibility job remains. Record actual paths and both old/new
installed versions in release acceptance.

The previously proposed app-bundle association is withdrawn before
implementation at the owner's request; no such bundle was installed.

The superseded executable and LaunchAgent are removed at activation. There is
no command alias or parallel daemon. Profiles are explicit owner-selected
absolute paths; their adjacent control socket is independent of the binary
installation directory. Reuse an existing profile in place when other local
consumers already monitor its socket. This is one configured socket, not an alias.

Renaming the service does not rotate its RemotePairing identity. A local record
passing validation and an open listener are prerequisites, not authentication
proof. On `pair_verify_failed`, use the explicitly authorized device-initiated
bootstrap documented in README. Use the selected host's pairing label and a
host identifier independent of the Mac hostname and Xcode pairing. The
upstream exchange persists that identifier, IRK and keypair together; normal
acquisition reuses the record without changing identity. Preserve the selected
phone's configured profile and location credentials. Pairing acceptance requires
the phone to retain the component in its paired list and an authenticated active
session to survive bootstrap exit. Pairing, Xcode reachability, installation
readback and capture acceptance remain separate observations.

## Build and install ownership

### Independent Mac bridges

MacBook Air and Mac mini each run their own per-user service.
Each host owns a separate profile, control socket,
RemotePairing identity and key material. Pair the Mac mini independently;
do not copy the MacBook's pairing record or alter its trusted identity.
Installing a binary does not establish a second authenticated bridge.

Mac mini is intended as the persistent host while MacBook Air remains available
for development and OS reinstallation. Select the host explicitly through its
local CLI, using SSH when operating the other Mac. There is no automatic host
discovery, failover or shared operation lock between the two daemons. Send app
lifecycle and location operations through one selected host at a time; concurrent
phone operations from separate bridges are not an accepted capability.

Each host needs its own first authenticated session while the iPhone exposes
RemotePairing on Wi-Fi. A second bridge does not provide cold acquisition on
pure cellular networking or preserve a session interrupted by replacement of
the phone's own VPN app. Lyo Proxy currently stores one Location host connection;
changing that host requires an explicit profile import after the target bridge
has been paired and its Location endpoint configured.

Mac mini deployment acceptance must separately record binary installation,
independent pairing, LaunchAgent activation and an authenticated active session.
Do not disturb the MacBook bridge to validate installation on the Mac mini.

On September 17, 2026, the existing 1.3.2 binary was installed on Mac mini.
Device-initiated pairing used pymobiledevice3 11.12.4 in an isolated environment,
a fresh host identifier and the requested **iOS OTA Mac Mini** name. The saved
record matched that identity and retained its host IRK and intended phone ID.
Its own profile and pairing record are mode 0600. The per-user LaunchAgent has
RunAtLoad and KeepAlive enabled and reported running. After the pairing process
exited, Mac mini reported `active`, generation 1, while MacBook Air remained
`active`, generation 3, with its previous counters unchanged. No app install,
location operation, VPN toggle or MacBook service restart was performed.

On December 16, 2026 the phone still showed a single **iOS OTA** row with
a laptop icon. Its screen-sharing history included intervals matching the
Mac mini's live display sessions. The separate **Mac mini** row showed
a different pairing date from the September component registration.
The hosts had distinct public keys and host identifiers for the same
phone. Each independently read an installed app and completed a wireless
install on its original session after the switch to cellular.

The detail screen showed the fixed serial value used in the
[pymobiledevice3 11.12.4 pairing metadata](https://github.com/doronz88/pymobiledevice3/blob/v11.12.4/pymobiledevice3/remote/tunnel_service.py#L1844-L1852).
The repeated metadata could explain the presentation. The fields iOS
uses to group entries remain unverified. Diagnose each Mac through its
chosen profile, authenticated read and service check. Keep both trusted
records intact. Do not rotate keys or remove a row to change its icon.

When measuring idle time on a shared Mac, check for other work. A
stable session can still be transferring an app or streaming frames.
Compare the same daemon's PID, cumulative TCP counters, install count
and session identity at the start and end before the next device read.
If the counters change, separate the active interval from idle timing.

| Stage | Authority |
| --- | --- |
| Source compilation | Xcode / `xcodebuild` |
| Development signing | Xcode and Apple's signing assets |
| Bridge reachability | Tailscale plus the configured iPhone Tailnet IP |
| Pair verification | The configured owner-only RemotePairing record |
| Warm session | The long-running iOS OTA daemon |
| App transfer | Streaming zip conduit over the live RSD session |
| App removal | InstallationProxy for one explicit bundle identifier |
| Success readback | InstallationProxy exact bundle/version/build, or verified absence for removal |

iOS OTA consumes an existing signed `.app`. It does not become an Xcode Run
Destination, select a signing team, modify a project, or weaken iOS signature
validation.

## Session lifecycle

```text
waiting_for_listener -> connecting -> active -> installing   -> active
                                      |    \-> uninstalling -> active
                              |       |            |
                              |       +------------+ service failure
                              |                    v
                              +--------------> recovering
                                                    |
                       later lifecycle operation ---+----> active

outer packet pump terminates -> session_lost -> waiting_for_listener
```

An InstallationProxy, ZipConduit, or RSD request failure does not by itself
destroy the outer warm tunnel. Only termination of the outer packet-dispatch
loop releases the session. This prevents a recoverable service error from being
misreported as successful connectivity while also avoiding self-inflicted cold
reacquisition.

## Network boundary

RemotePairing acquisition requires iOS to expose its listener. Any Wi-Fi
connection can activate it, and Tailscale lets the Mac reach the explicit
iPhone endpoint without Bonjour or a shared LAN. Once verified, both outer TCP
connections remain open while Tailscale changes underlay from Wi-Fi to cellular.

This is warm-session continuity, not pure-cellular discovery. If the outer
session terminates while the phone is cold on 5G, the daemon waits until Wi-Fi
causes iOS to expose RemotePairing again.

## Source and dependency boundary

### Userspace tunnel bulk transfer, 1.5.1

The maintained Link Core patch uses a 16,384-packet outbound queue and enables
`tcpip.TCPSACKEnabled` on its userspace TCP stack. The previous 1,024-packet
channel could fill during a bulk write and discard packets before the reliable
outer transport delivered them. SACK permits recovery of multiple gaps without
serial loss recovery across successive round trips. The queue remains bounded;
its larger burst allowance does not guarantee lossless behavior for every
traffic pattern. The existing single tunnel and ownership model remain in force.

Upstream PR #2 changes only the downstream patch. Accept it against current
`main` with the normal affected-package, project, race and vet gates. Retain
the external contributor's source history. A release also receives its own
module identity and CI result; contributor measurements are not deployment
acceptance for the owner's phone or cellular network.

The tested Darwin ARM64 binary, source commit, patch digest and release receipt
are published to digest-qualified keys in Chicago Garage bucket `repos` before
distribution. Both Macs receive that exact artifact from Chicago. Validate the
existing profile, service ownership, idle phone-operation state and reachable
RemotePairing listener before each sequential daemon activation. Preserve the
other Mac's active tunnel while one is replaced. Verify each installed version,
new active tunnel and independent exact App readback. Chicago stores and
distributes the Mac release; it does not run a Darwin daemon or acquire another
pairing identity. No central job scheduler is added by this release.

- Sole Git authority: `https://github.com/lyo-eos/ios-ota.git`, branch `main`;
- Secondary Git backup: `win-desktop-codex:N:/Git/ios-ota.git`, the same bare
  repository visible at `/Volumes/NAS/Git/ios-ota.git`. Ordinary pushes publish
  to GitHub first and NAS second. Contabo has no source or release role;
- Go toolchain: `1.26.5` for macOS arm64;
- Link Core upstream: `danielpaulus/go-ios` commit
  `ce32daee2115b3d25eebb1f23cfa892df0e82503`;
- maintained downstream change: `patches/link-core-tailnet.patch`.

The installer verifies the Go archive checksum, verifies the exact upstream
commit, and fails if the patch no longer applies cleanly. Generated dependency
source, caches, profiles, pairing records, logs, and binaries remain outside
Git under the selected runtime root. Existing protected profile and credential
locations are explicit configuration paths, not naming aliases.

## Security invariants

- Pairing records and profiles must be owner-only regular files.
- Pairing private key material is never copied into a profile, log, or response.
- The RSD-reported identifier must match the configured RemotePairing identifier.
- Install and uninstall requests share one serialization boundary. Install
  accepts only an existing code-signed `.app`; uninstall accepts only one exact
  syntactically valid bundle identifier and never a wildcard.
- Success requires post-install presence readback or post-uninstall absence
  readback.
- No command changes Tailscale ACLs, enables Developer Mode, edits Apple's USB
  pairing database, republishes Bonjour, or falls back to TestFlight.

## v1.1.0 cold-validation contract

The `uninstall --profile <profile> <bundle-id>` command removes one explicitly
named development app and its iOS data container through the daemon-owned warm
session. The short-lived CLI never opens a second RemotePairing tunnel. The
owner-only control request, InstallationProxy removal, and absence readback all
run under the same operation lock as installation. A service failure enters
`recovering` while retaining the outer tunnel; it is never reported as a
successful removal. The command owns no archive, backup, wildcard, bulk-delete,
or implicit current-app policy. Callers must treat successful removal as
irreversible local-data deletion and reinstall the desired signed app
explicitly.

Source commit `4aef0a7` implements this contract as iOS OTA 1.1.0.
Repository unit tests, race tests, `go vet`, the pinned Link Core `ios`,
`tunnel`, `installationproxy`, and `zipconduit` tests, and an independent
versioned binary build passed. At that checkpoint the installed LaunchAgent ran the 1.1.0 binary.
Its first physical cold-removal attempt remains pending because iOS had not
reopened the configured RemotePairing listener after the preceding warm
generation was intentionally closed; no app or data container was removed in
that waiting state.

## v1.0.0 runtime acceptance

The canonical identity cutover passed on 2026-08-31 from source commit
`2c3a1ad72747c56aa8d8d54c44a2f2296da31cd1`:

- the pinned Link Core package tests, repository unit tests, race tests and
  `go vet` passed;
- the installed `ios-ota` reported version `1.0.0`, the pinned Link
  Core commit and patch digest, and its binary SHA-256 was
  `21d34fd59e5cf8903c3017d67480e08a895b836ed8abc190c99fa5057834baa5`;
- the schema-4 profile was copied byte-for-byte with mode `0600`; `doctor`
  accepted build metadata, profile, pairing record, Tailnet peer and the live
  RemotePairing listener;
- `ios-ota` acquired generation 1 and became `active` as
  the only loaded deployment job and process;
- the new daemon reinstalled the exact signed app already present on the phone,
  reached `InstallComplete` and `DataComplete`, performed its own bundle
  readback and advanced `install_count` to 1;
- CoreDevice independently read back the same product, bundle, version and
  build, then completed a terminate-existing foreground launch;
- only after that acceptance, the superseded LaunchAgent plist and runtime
  root were removed. The pairing record remained at its external authority.

## v1.2.0 capture candidate, design revision 6

Capture reuses the existing verified Session and returns raw PNG bytes over the
local control socket. The generation is recorded while the operation lock is
held. Build/test artifacts and the Go workspace belong to the current checkout;
installation and service activation are separate operations. The native XCTest
route replaces the earlier optional WebDriverAgent direction. On 2026-09-08,
user-authorized activation replaced the installed executable with capture preview
3 and restarted the same LaunchAgent without changing its profile or pairing.
The deployment session recovered; physical screenshot acquisition timed out.
See Remote Capture for the activation evidence and outstanding capture checks.

Preview 6 adds native testmanagerd execution to the same serialized session.
The authenticated RSD handshake supplies the device OS version. Selected tests
use the RSD testmanagerd, appservice and openstdio services, without local Xcode
discovery or usbmuxd. A private result directory holds structured completion
results and original PNG attachments. Client disconnect and timeout cancel only
the inner operation. Passing requires each selected method to finish exactly
once and every required PNG to exist and decode completely.

## Build metadata authority

Module version and pinned Link Core commit are Go constants consumed directly by
the CLI. The build script reads the same pinned commit for dependency checkout,
and injects only the actual downstream patch digest. The version command runs
the shared metadata validator before returning success, closing the previous
gap between a passing build/test and a doctor-rejected version.

Capture discovery revision 1.2.0-design.7: screenshot and XCTest operations obtain an identity-verified fresh RSD snapshot over their existing tunnel before using developer services. The acquisition map is installation bootstrap data, not permanent capture readiness. See remote-capture.md.

Capture preparation revision 1.2.0-design.8 revision 2 adds a run-scoped screenshot-only endpoint for native XCTest gestures. The test owner retains the operation lock; an independently opened Instruments service supplies original PNGs to the signed runner. Tailnet-only bind, random per-run token, exclusive request handling and context cancellation bound the endpoint. That preview8 checkpoint was preparation only; the later iOS OTA location release below is now active. See remote-capture.md for clock and acceptance rules.

## iOS OTA 1.3.0 location acceptance, 2026-09-12

The canonical `ios-ota` binary and LaunchAgent are active. The existing explicit
profile and adjacent owner-only socket were retained in place, preserving the
local Lyo Nodus status consumer; pairing was not repeated. The old executable
and LaunchAgent were removed. Both Git authorities now use `ios-ota.git`.

The full pinned dependency, local CLI/session/HTTPS tests, race checks and vet
passed. Lyo Proxy 0.3.0 (8) was installed before the acceptance run. Its native
XCTest then passed actual set, fresh simulated CoreLocation, app switching,
coordinate update, clear and fresh non-simulated CoreLocation. Receipt in the
Lyo Proxy checkout: `.build/location-host-acceptance-build8/result.json`, one
passing test and five screenshots, outer generation 1. Screenshots were visually
inspected. This is not a universal third-party-app acceptance claim.

The host accepts only pinned TLS 1.3 requests from the authenticated client.
The phone needs a narrowly scoped ATS exception for Tailnet IPv4 because iOS
17+ otherwise disallows relaxing IP-certificate trust to this private anchor.
No phone-side VPN configuration is created by location.

### Location renewal acceptance (2026-09-17)

`go test -race ./internal/linkcore ./cmd/lyo-nodus-ios-ota` passed. The service was upgraded to 1.3.2 and its existing certificate refreshed for 100.87.87.50:61443, preserving the key, token and device profile. Normal certificate/hostname verification and authenticated GET returned HTTP 200 with phase idle. The owner-only connection document was staged into the installed phone app Documents/lyo-proxy-location.json through its paired CoreDevice channel. Phone import and a fresh system-location mutation were not exercised.

### Persistent Location 1.4.0 verification (2026-09-17)

The previous read-only service probe required 11.874 seconds before any location
command, exceeding the old ten-second HTTP mutation budget. The fixed design
accepts intent immediately and gives the host worker one deadline through RSD,
channel negotiation and command reply. The complete scripts/test.sh passed
(upstream affected packages, service tests, race tests and vet). Additional DTX
race tests passed for caller-owned deadlines, blocked-write cancellation and
peer disconnect. Service tests cover refresh recovery, replacement tunnels,
Restore racing with a late Set, superseding slow discovery, pending failed
Restore and HTTP cancellation while discovery is blocked.

The inspected 1.4.0 binary was activated on MacBook using the existing profile,
LaunchAgent, certificate, token and pairing. The new daemon acquired generation
1. Live Restore and target-persistence acceptance are in progress; source tests
and service readiness do not establish physical CoreLocation acceptance.

The intermediate 1.4.0 live Restore was accepted in 0.046 seconds and reached
idle after 32.292 seconds during an OTA app transfer. Subsequent lifecycle review
found that Link Core's context-bound socket still inherited the attempt lifetime;
that ownership defect is removed in 1.4.1. A real TCP/DTX fixture must verify the
same socket accepts further commands after the opening and first-command
contexts are cancelled. This intermediate release is not persistent acceptance.

The 1.4.1 complete test entry passed, including the real TCP/DTX lifetime test.
The Instruments and DTX location cases also passed under the race detector.
The existing MacBook LaunchAgent now runs the inspected 1.4.1 binary. Activation
waited for the old job to finish removal before bootstrap; the profile, pairing
and TLS authority were preserved. The current target was captured immediately
before activation and submitted to the new daemon. 41 consecutive active status samples spanned 86.89 seconds with the same command
timestamp and no error; the owner subsequently confirmed tested system readback.
The phone's installed 0.16.0 (35) identity was independently read through
InstallationProxy. Optional native background/relaunch testing was not accepted:
iOS cancelled LocalAuthentication before the test executed, and that run was
cancelled after the owner confirmed their manual test. The current target remains
active. Detailed receipts are under the Lyo Proxy checkout .build/location/.

## OTA 1.5.1 Chicago publication and Mini acceptance, 2026-11-06

[PR #2](https://github.com/lyo-zjz/ios-ota/pull/2) was updated against current
main and merged as `8d2fb17d634582423766b600c150c4876bd094de`, preserving the
contributor's commit. The external-contributor workflow was approved after
review; the obsolete original run was cancelled. The updated PR's
[CI run 42182431721](https://github.com/lyo-zjz/ios-ota/actions/runs/42182431721)
passed. Merge CI also passed. Release source
`02d04ff281de13148f93e5ce10f1d5d401b81ae6` declares module version **1.5.1**;
its [CI run 42182878183](https://github.com/lyo-zjz/ios-ota/actions/runs/42182878183)
passed. The normal local `scripts/test.sh` passed all affected Link Core and
project packages, project race tests and vet. No phone transfer benchmark was
performed here; the contributor's measured 61% remains its own same-Wi-Fi result.

The normal pinned Go 1.26.5 build on Mac mini produced a strictly verified,
ad-hoc-signed Darwin ARM64 executable of **10,615,200 bytes**, SHA-256
`13afc4af1d71b7ee82a6c0ffec120a30ac8f890037d010d72e0728c87ca70f65`.
The pinned Link Core commit remains `3ebc297691a9e364772aef027744ebc0c49421a5`;
the patched source digest is
`34a0019587bcde83fc9e41c9bffbb97c3a757d968c4a4e1c523cacdbf84c0756`.
Chicago published and fully read back that executable in Garage bucket `repos`:

`lyo-nodus/releases/ios-ota/1.5.1/13afc4af1d71b7ee82a6c0ffec120a30ac8f890037d010d72e0728c87ca70f65.darwin-arm64`

The adjacent `.release.json`, `.test.log` and `.mac-mini.acceptance.json`
objects hold immutable provenance, verification and installation evidence.
Mini received the binary retrieved from Chicago's Garage readback, rather than
installing a separately rebuilt copy. Chicago did not install or run the Mac
daemon. Its existing Fleet artifact-store client provided the controlled object
access; the provider software catalog and server runtimes were not changed.

At `2026-11-06T07:49:40.197490Z`, Mini accepted **1.5.1**, replacing daemon PID
68118 with PID 19339. The existing LaunchAgent, profile, pairing identity and
control-socket configuration were preserved. The new daemon was `active`,
generation 1. Independent InstallationProxy readback through its new tunnel
confirmed `dev.lyo.nodus` **2.81.1 (275)**. Core and native App Server process
identities and creation times were unchanged. This is daemon/tunnel/readback
acceptance; no App installation, UI launch or new location effect is claimed.

Mini's existing `doctor` reports `tailscale CLI is missing` because the official
Tailscale executable is absent. It still verified build metadata, profile and
pair-record protection. Direct TCP connection to the configured RemotePairing
listener and authenticated App readback both succeeded before activation, and
the new tunnel plus readback succeeded afterward. The diagnostic CLI limitation
is recorded separately from the demonstrated private route and Apple session;
no Tailscale installation or doctor implementation change was made.

MacBook Air was unreachable over both direct SSH and the Chicago jump path.
The user explicitly deferred waking it and requested completion of the other
steps. **Air is not upgraded or accepted by this release.** Its identical
artifact and receipts are ready in Chicago; its last accepted version is 1.5.0,
not a live version observation from this run. Distribution/activation and
independent phone readback remain pending until that Mac returns. Do not report
both Macs as updated or its retained location state as inspected.

One release owner held Chicago lease
`a262f3f9-f714-4466-b852-ba955219ab25` from `07:45:45.222604Z` through
`07:51:20.279533Z`. It was released after publication, Mini installation and
receipt readback. Source, contract and acceptance commits are delivered by
ordinary push to GitHub first and the NAS bare backup second.

## OTA 1.5.0 service acceptance, 2026-11-04

Source `499a45c` is installed at the canonical executable on Mac mini and
MacBook Air. The versioned artifact passed strict codesign verification. Each
activation checked the preceding installed identity, an active tunnel with no
install/uninstall operation and a reachable Apple listener. The existing
LaunchAgent, profile, pairing record and socket paths remain unchanged; Air
retains its configured location driver. One Mac retained its tunnel while the
other daemon was replaced.

Both new daemons recovered to active generation 1 and answered the newly added
`app-read`. Mini read `dev.lyo.nodus` 2.69.4 (251) at 06:11:09 UTC; Air independently
read the same identity at 06:12:18 UTC. These observations accept the service
upgrades and exact installed-App lookup. No App installation, launch, capture or
new location effect was performed in this boundary. Nodus candidate signing
still requires the existing Air Keychain permission; it is not an OTA failure.
