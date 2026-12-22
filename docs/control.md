# Control

Revision 2.26.1 · 2026-12-22

Control (`control`) runs on the paired Mac. Use it with an unlocked portrait iPhone
on iOS 27 with Developer Mode and the developer image available. The Mac runs the
command loop, decodes video, recognizes text, matches controls and checks the
result. The phone runs its usual system services. A signed test runner stays
available for automated application tests. There is no phone shell or cloud OCR.

Choose Live to see the display and direct individual actions, Native for
accessible controls without video, or [Local Execution](#local-execution)
to have the Mac work toward one visible goal. All three share the paired
bridge and the same exclusive input lease.

## Connection lifetime

Check the selected profile before operating.

~~~sh
"$OTA" status --profile "$profile"
"$OTA" doctor --profile "$profile"
"$OTA" control --profile "$profile" --check
~~~

Status is a local snapshot. A live session reports an opaque random ID, the UTC
time it became ready and elapsed time. Compare ID and generation before and after
a network change. Generation alone can repeat across daemon launches. A new
ID means reacquisition. A check refreshes Remote Service Discovery (RSD) and
validates the phone identity without starting media, reading the screen or
sending input. Control first recognizes a fixed local test image in Chinese
and English. The installer runs `"$OTA" control --prepare` to verify and
warm this model without a profile or a phone. For managed deployments
run `--check` with the profile to validate live recognition and services. A new executable can incur model preparation time. An advertised service still needs an actual operation to prove
that it works. A cold pairing listener can coexist with a working session.
The doctor distinguishes the configured endpoint from an authenticated
round trip. The network client need not expose the Tailscale command line.

iOS OTA keeps one Apple RemotePairing connection per running Mac, independent
of terminal clients. It retains the control socket and TLS-PSK data tunnel,
along with the userspace network stack, across operations. A service error
closes only the affected operation. Outer transport loss invalidates the current session and cancels
its device operation before the daemon waits for cleanup. It immediately
tries the configured listener again. Fast retries for an unavailable
network or a refused endpoint begin at 250 ms, doubling up to the
profile interval. Identity errors always use the profile interval.
This cannot turn on the iPhone's RemotePairing listener. A route
timeout is not evidence that the phone is reachable. There is no idle media stream, periodic dummy input
or timeout that retires a healthy idle tunnel.

To test continuity, run a check on Wi-Fi, repeat it after switching to
cellular, leave the bridge idle for more than 30 minutes, then repeat the
check. Record only the session ID, generation, losses, elapsed time and
successful results. A cellular-only cold connection is a different experiment.
Keep the other Mac online when upgrading a daemon.

## Choosing a fast observation path

For a visible task, keep one Live session with feedback open. A verified
response can contain both the match and the next settled view. Read again
only when the view is missing, stale or insufficient. Local Execution can
finish one bounded navigation goal in that session. The Mac overlaps text
recognition with the end of the quiet interval but checks the most recent
screen again before publishing the result.

When a control identifier suffices and video is unnecessary, keep a Native
session open. The same connection can return the verified control tree
and capture a single picture on request. This route uses remote accessibility,
Universal HID and the screenshot service. It does not use XCTest or negotiate
DisplayService. Neither route can infer an action's outcome from dispatch.

See the [iOS OTA skill](../skills/ios-ota/SKILL.md) for the agent workflow.

## Mac command loop

Use a short read for one inspection, a watch for changing screen text or
a bounded interactive session. Select a duration from 1 through 1800 seconds.

~~~sh
"$OTA" control --profile "$profile" --read
"$OTA" control --profile "$profile" --watch --duration 30s
"$OTA" control --profile "$profile" --live --duration 5m
"$OTA" control --profile "$profile" --live --local-execution --duration 5m
"$OTA" control --profile "$profile" --duration 5m
~~~

The interactive command reads one JSON-RPC 2.0 request per line from standard
input. Each request has an ID. Results and events go to the caller, never
to the daemon log. A script can pipe a single request and close its input.
The Mac accepts a fixed set of device operations. It never executes commands
supplied by a phone or a web page. For example, after checking the app and
page, find one visible label before requesting a tap.

~~~json
{"jsonrpc":"2.0","id":1,"method":"read"}
{"jsonrpc":"2.0","id":2,"method":"find","params":{"text":"Voice"}}
{"jsonrpc":"2.0","id":3,"method":"tap","params":{"text":"Voice","expect":{"text":"Voice Transcription"}}}
{"jsonrpc":"2.0","id":4,"method":"stop"}
~~~

Prefer stable identifiers when available. Read accessibility descriptions
on demand. Screen recognition processes current decoded frames on the Mac independently
of the accessibility service. Retain only bounded recent results. A pending
or failed tree fetch cannot supply a previous page's identifiers.
Observation waits may repeat a read until the evidence deadline. Only a
read can repeat. No verification error dispatches the operation again. Preserve the
source and frame or observation time on each reading. Reject ambiguous targets
and stale targets. Never include secure control values.

Keep one gesture in flight. Only linked navigation decisions can be queued. A dispatch receipt confirms only that input was sent.
A requested postcondition must be observed after input on the same session.
Distinguish inputs that never went out, sent actions awaiting verification,
verified outcomes and uncertain outcomes. Never retry input on a dropped
response or resume it on a new generation. End capture on stop, closure,
duration expiry or session loss. Release held input before closing the inner
services. Keep microphone and camera workflows on the default Live source.

## Local Execution

Run `control --profile "$profile" --live --local-execution` on the paired Mac.
The ready message advertises `mode: "local-execution"` and its goal methods.
Feedback defaults to text. Choose `--feedback image` for the final picture.
Standard live feedback actions, native tree reads and phone-keyboard typing
remain available. No hardware keyboard, pasteboard or phone app is required.

Use the revision in the last delivered view and a unique, visible heading
as `anchor`. Local goals require the full view. Clear any previous rectangular
focus with `read` and `{"focus":{}}`. Inspect a fresh `read` if the page has changed. Each example
is an independent request on its own observed page.

~~~json
{"jsonrpc":"2.0","id":1,"method":"locate","params":{"revision":3,"anchor":"Select Region","text":"Canada","direction":"down","max_swipes":5}}
~~~

`locate` stops on the visible row without tapping. Only an exact, unique
label inside the list counts. A direction of `down` reveals later rows and
`up` reveals earlier rows. With no direction the Mac only checks the current
view. The optional `area` is a normalized [left, top, width, height] rectangle
below the heading for the scrollable list. By default the Mac uses the area
below the heading. Supply a tighter rectangle to exclude fixed toolbars.
Keep the heading in place and the target fully within the list.
Automatic scrolling needs at least four
distinct row positions. If the heading collapses or too few labels are
visible, inspect the latest page before making a new decision.

~~~json
{"jsonrpc":"2.0","id":2,"method":"open","params":{"revision":17,"anchor":"Settings","text":"General","expect":{"text":"About"}}}
~~~

`open` can use the same list options. It requires a new visual `expect`
label, absent before the tap. It selects the named row once and verifies
the destination. Reserve this for navigation. Keep actions such as sending,
deleting or purchasing separate. The Mac cannot infer the consequences
of arbitrary labels.

~~~json
{"jsonrpc":"2.0","id":3,"method":"adjust","params":{"revision":25,"anchor":"Editor","label":"Size","value":5,"increase":"Larger","decrease":"Smaller","max_steps":6}}
~~~

`adjust` reads a single label with a decimal integer such as `Size 2`.
It chooses the named increase or decrease control from the current value.
It checks each one-unit transition before another tap. If the target is
already visible, adjustment succeeds without input. If the required change
exceeds the budget, no input is sent.

Both `max_swipes` (when scrolling) and `max_steps` default to 6 and allow
1–12. The optional whole-goal `timeout_ms` defaults to 20000 and allows
100–60000. Each release gives the next observation up to five seconds.
The session deadline takes precedence. Keep stdin open until
the reply. A stop request, input closure, loss of the session or a timeout
ends work. Wait for the reply before the next request, except for linked
navigation segments. No gesture is retried or
continued on a new connection.

Inspect `verified` and `outcome`, plus `reason` on a stop. `swipes` and
`taps` count acknowledged releases for this goal. A release from an
earlier request is invalid. `response_ms` includes all steps and the final
feedback. `timing` divides that interval into touch, observation and
feedback milliseconds. On success `match` identifies the verified label in
the last observation. A changed picture or a successful release alone cannot
prove the goal. Inspect the returned view or read again before deciding
what to do after a partial result. A duplicate target, a missing heading,
no list progress or an unexpected value stops the request. The ordinary
Live and Native modes do not accept these goal methods.

Measure the Mac's per-page list decision cost independently from device
transport, video, OCR and model turns. After building, run this benchmark.

~~~sh
source .build/build-env.sh
GOWORK="$workspace_file" GOCACHE="$cache_directory/go-build" GOMODCACHE="$cache_directory/go-mod" \
  "$go_binary" test -run '^$' -bench '^BenchmarkLocalListDecision$' -benchmem ./cmd/lyo-nodus-ios-ota
~~~

### Batch and streaming navigation

Use `navigate` with `--live --local-execution` for a known path through
visible menus. Each entry is both a visible row and the title of the page
it opens. Choose this only for navigation. Do not use a path for submission,
payment, account changes, permission prompts, deletion, or any action whose
effect is unclear. OCR alone cannot classify the consequences of a label.

For example, if the displayed heading is Settings and the first row and
destination names are known, send one request with the current revision.

~~~json
{"jsonrpc":"2.0","id":41,"method":"navigate","params":{"revision":7,"anchor":"Settings","path":["General","About"]}}
~~~

The Mac resolves a unique row on each current screen. It verifies that a
newer settled picture after release shows that label in the top quarter
above its old row and the old heading has left its position. Only then can
the next row be selected. Rows must already be visible. Use `open` for
scrolling or a different postcondition. Use `locate` for discovery.

Alternatively, stream decisions as complete JSON lines. The next line may
arrive before the preceding reply. This is the only pipelined input form.
Keep stdin open and collect each response by ID.

~~~jsonl
{"jsonrpc":"2.0","id":51,"method":"navigate","params":{"revision":7,"anchor":"Settings","path":["General"],"more":true}}
{"jsonrpc":"2.0","id":52,"method":"navigate","params":{"after":51,"path":["About"]}}
~~~

A continuation must be the next request. Use the preceding ID in `after`
and a fresh ID for the new request. Omit revision, anchor and timeout when
continuing. A successful `more` segment returns the matched heading without
an intermediate view. The last segment returns the current feedback view
when available. `completed` counts confirmed pages in this segment, while
`taps` counts acknowledged releases. Check each segment. On failure inspect
the current page and never replay the path or an uncertain tap.

The entire path permits one through eight transitions with no page repeated,
including the initial heading. The first request owns the whole time budget
(default 20 seconds, `timeout_ms` from 100 to 60000). A continuation cannot
extend it. A changed revision, intervening request or failed step invalidates
the continuation. Send `stop` to cancel, or close input. Cancellation cannot
undo a dispatched touch.

#### Measure the navigation loop

After building, run `python3 testing/measure_navigation.py --trials 6`. Pass
`--baseline /absolute/path/to/earlier/client` to use that client for the six
independent `open` requests. The other two runs use the current build. The
script alternates test order and measures through the final verified reply.
It uses a private test socket, HEVC frames, real Mac text recognition and
a simulated 65 ms tap. The next menu is drawn only after the right row is
selected and its vertical position alternates. In streamed mode the next
decision arrives during the preceding tap. Measurements exclude startup,
actual phone transport, animation and model latency. No device is contacted.

## Feedback for agents

Control 2.18.0 supports a request and response loop over the live decoder.
Choose one output format when opening the session.

~~~sh
"$OTA" control --profile "$profile" --live --feedback text --duration 5m
"$OTA" control --profile "$profile" --live --feedback image --duration 5m
~~~

The Mac continuously observes the video. With feedback enabled it omits
unsolicited motion and recognition events. Read `ready.params.view` for the
initial screen. Each `tap`, `swipe`, `button`, `launch`, `key` or `type`
can include `result.view` in the same reply. Send one request at a time.
For example, after seeing the desired control on revision 17, send

~~~json
{"jsonrpc":"2.0","id":1,"method":"tap","params":{"revision":17,"text":"Details"}}
~~~

Each view identifies its revision, frame and reception time. Text views
give `items` as `[text,x,y]` triples with normalized center coordinates for
confident visual matches. Check the intended region and any duplicates
before choosing a point. Image views contain `jpeg`, a Base64 JPEG of the
same checked frame, up to 960 pixels on the longer side. The Mac never
writes these images to disk. Treat replies as private. Use `tree` on demand
for native control state. Use ordinary `--live` for continuous screen events
and label tracking.

A new view must come from a later settled revision and pixels received
after release. This is visual evidence for the next decision. Only an
explicit `expect` can set `verified`. A visual change alone cannot confirm
the intended outcome. The Mac waits at most 1.5 seconds for a view, with
time spent on an explicit expectation counting against that wait. A missing
view leaves the receipt intact. Request `read` for a fresh view on a quiet,
unchanged or still-moving page. A stale screen rejects input and can return
the latest view in `error.data`. Inspect it before making a new decision.
Never resend uncertain input. Live feedback does not queue actions. Only
an explicit goal in Local Execution can navigate or adjust a value
across multiple observations. Each subsequent step depends on new evidence.

In 2.18.1 the next live notification wakes a visual expectation immediately.
After a swipe without a confirmed expectation, the client requires the
settled revision to survive one more 250 ms recognition interval. A newer
revision replaces a transient drag or scroll state within the same 1.5 s
budget. Taps and verified expectations have no added hold. Check the
result before acting even when the picture looks stable.

For a released action, `response_ms` measures elapsed time on the Mac
from dispatch through verification and view preparation. It includes the
gesture duration. It excludes JSON encoding, output transport and the
agent's decision time. Compare it with the time between deliberate actions
to locate delays outside the controller.

### Focus on controls

For a named target below a clear page heading, provide `anchor` with
a visual text tap in feedback mode. Use the last delivered revision.

~~~json
{"jsonrpc":"2.0","id":9,"method":"tap","params":{"revision":31,"anchor":"Settings","text":"General","expect":{"text":"About"}}}
~~~

Control 2.21.0 checks the exact heading and target on the delivered
view and the latest recognized picture. Both must be unique, confident,
in the same locations and locally unchanged. An unrelated change can
advance the screen revision without forcing a second agent decision.
A new check against the decoder immediately precedes the single tap.
No input is sent if a label moves, changes or becomes ambiguous. This
requires two separate labels. It does not apply to raw points, native
controls or swipes. Use rectangular focus below for continuous motion
that prevents a whole-page reading.

When part of a page keeps changing, select its heading and the control
area needed for the next decision. Read both rectangles from live video or
native controls. Use normalized left, top, width and height. For example,

~~~json
{"jsonrpc":"2.0","id":2,"method":"read","params":{"focus":{"anchor":"Notes","heading":[0.2,0.05,0.6,0.06],"area":[0,0.82,1,0.15]}}}
~~~

The two rectangles must be separate. Control 2.21.1 also accepts a
navigation button beside or above its heading. Put the title in
`heading` and the icon in `area`. A raw tap still requires the current
focused revision. Read the whole page again after navigation.

This replaces the previous observation. The image still shows the whole
page. Inspect the current target before acting. Only recognized elements
in the two regions are retained. The heading must match exactly once
before a tap. Taps and phone keys must remain in the control area. Drags
and continuous touch are disabled until focus clears. Re-select the area
after a layout change. Use `read` with `{"focus":{}}` to clear focus.
An image read can return a preview with no usable revision. Inspect it
to choose which controls to read. It cannot authorize input.

## Phone keyboard

In Control 2.20.0, use `--live --feedback text` or `--live --feedback image`
with the iPhone keyboard. These sessions reject `--keyboard` and
`--clipboard`. Choose an ordinary editable field on the intended page.
Check its current text and keyboard. Supply the last delivered revision
and a unique, confident visible label above the keyboard as `anchor`.

~~~json
{"jsonrpc":"2.0","id":7,"method":"type","params":{"revision":12,"anchor":"Notes","value":"ceshi","candidate":"测试"}}
~~~

For a single spelling use lowercase letters from a visible QWERTY layout.
Without a candidate the phone keeps its current composition. For Chinese
use Pinyin and the exact desired `candidate`. Full spellings reduce
ambiguity. If the keyboard offers a known phrase for initials, a shorter
spelling such as `csxx` with `candidate` set to `测试消息` can save
touches. Availability depends on the active keyboard and its dictionary.
A missing candidate leaves the current spelling in place. Do not append
a replacement spelling to an unresolved composition. To enter several words,
separate both the spellings and their corresponding candidates with one
ASCII space. The separators do not enter the draft. Limit the complete
`value` to 48 bytes and `candidate` to 96 bytes, including separators.

~~~json
{"jsonrpc":"2.0","id":8,"method":"type","params":{"revision":19,"anchor":"Control Fixture","value":"ceshi xiaoxi","candidate":"测试 消息"}}
~~~

Keep the heading, draft, suggestion strip and letter keys visible.
If using focus, include the draft and keyboard in the control area.
The Mac checks new video after each intermediate release. A visible
edit and an unchanged keyboard allow the next letter without a separate
text recognition pass. Recheck the heading and visible keys at word
boundaries. A candidate must match exactly once in the suggestion strip.
Before another word, the draft above the keyboard must show the selected
suffix. No candidate is inferred from its position.

`taps` counts confirmed releases, including any candidate taps. The
`timing` object separates `touch_ms` spent waiting for touch receipts,
`observation_ms` spent checking input and `feedback_ms` for the final
view. Check the returned view for the actual result. A partial or
uncertain action stops there. Never repeat a spelling after a timeout.
Use `read` to resolve the result. Sending is always a separate decision.

For a single deliberate keyboard touch, supply `key` with the latest
`revision`, the same kind of `anchor` and one normalized `point` on the
visible key or candidate. This allows individual decisions about keyboard
layout, punctuation and editing. Only a narrow caret change above the
keyboard may be tolerated between observations. A changed page or key
layout requires a new decision. Keep submission separate and check the
entire draft and destination first. Never type into protected fields.

## Live observation

In Control 2.26.0, Live uses a single Instruments screenshot reader on the
paired connection. It samples the screen without starting display sharing
or an audio session. This applies with text or image feedback, Local
Execution and ordinary screen updates. The ready message identifies the
source in `params.capture` as `screenshots`. Use these pictures for navigation.
Measure animation on the device. The image cadence depends on the link.

Date each screenshot at receipt on the Mac. Before a coordinate gesture,
read the screen again and check both the screen and the touch location
against the current revision. Accept only an unchanged, fresh result.
Input and captures use the same exclusive slot. A picture requested
before a gesture cannot be delivered after that gesture's release.
Allow one device screenshot deadline plus recognition for feedback.

Use `--live --stream` only when continuous video is specifically needed
and the phone's microphone and camera are idle. This selects
`capture: "display"`. System audio with Live requires that explicit choice.
An unavailable picture stops or invalidates a read. Control never starts
sharing the display to recover from an unavailable screenshot.

Use `--live` to receive JSON-RPC `screen` notifications while the same process
accepts commands. Keep standard input open. The phone's on-screen keyboard
remains available by default. This mode does not attach a keyboard, choose
an app or act on a match on its own. Keep output private. Recognized text
may contain personal information.

Before opening the stream, the live client exercises full
and scrolling recognition on a local bilingual video buffer. The first
run after a new installation or cache
eviction can take time to prepare the Core ML models. That time
does not consume the device lease or capture duration.

After `ready`, use the newest notification. Each `settled` state includes
recognized items and a positive `revision`. Coordinates use the full portrait
screen, including results recognized within a smaller area. Only a
`settled` notification supplies a revision for input. Revisions are local
to one session. Inspect `params.phase` on each `screen` notification.

| Phase | Meaning |
| --- | --- |
| `moving` | The previous revision is invalid. `region` covers the changed rows. An optional `shift_y` estimates content displacement between samples in screen heights, positive downward. |
| `partial` | `items` covers only the reported `region` during a scroll. This can be newly visible rows or a closer look at a requested label. |
| `settled` | A current reading replaces the last screen state. |
| `stale` | No sufficiently recent picture or sender confirmation is available. |
| `unavailable` | Recognition failed. Wait for a new settled reading. |

### Tracking a label

Use `track` inside a live session to follow one text label as a list moves.
For example, a client looking for Notebook can send

~~~json
{"jsonrpc":"2.0","id":8,"method":"track","params":{"text":"Notebook"}}
~~~

This starts no gesture. Set another text to change the target, or send
`track` with empty parameters to clear it. Only a unique, confident reading
in the observed region can start a track. When the exact text is present
with low confidence, Control can check its predicted region once more at
full resolution while the list moves. Between reads, the Mac estimates
the position from the original label's brightness pattern and the list's
movement. A `moving` notification can include `tracked` with `text`,
`source_frame` and estimated `bounds`. Changing or clearing the target
invalidates prior estimates. Discard a prior estimate when no match
is reported. These hints cannot resolve identical names outside the
observed area. A click still requires a new settled check.

### Acting on a screen

Use the revision from a settled notification or a fresh `read` when issuing
a live `tap`, `swipe` or `touch.down`. For example, if the current revision is
17 and a single visible item is labeled Settings, a client can issue

~~~json
{"jsonrpc":"2.0","id":1,"method":"tap","params":{"revision":17,"text":"Settings"}}
~~~

If the screen changed, inspect the new state before choosing another action.
Never replay the old input. A `touch.move` or `touch.up` continues the current
contact. Use `stats` for decoder and recognition counters without screen text.
Control 2.17.0 includes the last completed receiver interval in `video` once
the first report arrives. Use `video.elapsed_ms`, `video.packets`,
`video.media_bytes`, `video.frames`, `video.lost_packets` and
`video.skipped_frames` from the same interval. For a measured rate, subtract
two reports from the same session and divide the frame difference by the
elapsed time difference in seconds. A repeated report has no new interval.
The top-level `decoded` count can have advanced since the report.
`discarded` and `failed` count obsolete and failed recognition passes.
Check visual fidelity on a settled picture separately.
The result includes the client's cumulative user and system CPU time in
`cpu_us` and CPU time since stream startup in `stream_cpu_us`. Both
include the recognition worker through its latest response or exit.
`client_peak_rss_bytes` and `worker_peak_rss_bytes` report the client and
recognition worker separately. Their sum, `peak_rss_bytes`, includes the
loaded models. The peaks can occur at different times and shared pages can
be counted twice. macOS physical memory footprint is a separate measurement.
`hardware_decode` reports the actual VideoToolbox selection (`null` when
unavailable). `worker_restarts` counts worker restart attempts. These counters
exclude the phone, the bridge and independent system processes.
Send `stop` to end the operation. The client chooses every action.

Control 2.17.2 uses [PP-OCRv6 Small](https://www.paddleocr.ai/latest/en/version3.x/algorithm/PP-OCRv6/PP-OCRv6.html)
for local live recognition. `control --prepare`, `control --check` and live
`stats` report `live_model` and `live_compute_units`. Control requests
`cpuAndNeuralEngine` when Core ML exposes an Apple Neural Engine and
`cpuOnly` on hosts without one. Core ML schedules individual operations.
The worker uses a fixed detector input of 640 by 1280 with the Neural
Engine enabled or 640 by 640 to limit CPU memory use on other hosts.
It crops each line from the original luminance band. The final text
classification runs on the CPU.

`live_languages` in the two checks lists the model's advertised coverage
for Simplified Chinese, Traditional Chinese, English, Japanese and 46
Latin-script languages. The startup check tests Chinese and English at
two resolutions. Characters can still be misread, especially on cropped
or very long labels. The on-demand reader and read-only watch use Apple
Vision with automatic language detection. A `vision` source identifies
visual evidence in the protocol regardless of the recognition engine.

Build on the target Mac. The build verifies the pinned model resources
and limits each model to two input sizes on Neural Engine hosts or one
static input on CPU-only hosts. It installs the compiled models
and their notices under `control/pp-ocrv6-small` in the
[runtime root](architecture.md).
Keep that directory with the installation. No model download occurs when
starting a session. An incomplete model installation fails the local check
before the client requests phone access. A failed check identifies the
stage, including model loading, prediction or a mismatch on the full or
reduced bilingual sample. The diagnostic contains no recognized text.

Control runs one private recognition process for the live session. Only a
luminance band passes through its local pipe. A worker error or a two-second
recognition timeout causes `unavailable` and invalidates prior estimates.
Video stays connected. Control checks a fresh worker with the same model
before reading new pixels. Wait for a new `settled` state before acting.

Control processes the video in memory. It samples new pictures up to 20
times per second and limits recognition to one request at a time with at
most four starts per second. During vertical movement it sizes a partial
read to the newly exposed rows and spaces reads by the CPU time used by
the whole client. The budget can defer a new preview for up to half a second.
This limit excludes recognition time, scheduling and network delays.
A label recheck takes priority over the next preview,
within the same four-start limit. Preview recognition uses a smaller luminance image and
the same language settings as full-resolution, settled text. Motion detection continues
while recognition is delayed. The detector and text reader share the
sample that triggered the read. Each settled result and visual action
is checked against the latest pixels.
Settled reads take priority. The client's actual CPU usage can vary.
Control skips unchanged images, recognizes local
changes in padded bands and reads the whole screen after a transition.
Only the newest state is pending for delivery. The read-only `--watch`
shares the change detector, skips scrolling previews and prints settled
full-screen changes without enabling input. Neither mode starts a
background capture service.

Event-stream live mode requires `--keyboard` for hardware `key` or `type`.
For visible input use [Phone keyboard](#phone-keyboard). A normal tap on a phone
keyboard stays a touch. Clipboard access still requires `--clipboard`.

### Local video check

The normal `./scripts/test.sh` run includes the offline model check. It
also sends a bilingual screen, an empty band and the original screen to
one worker and checks that no labels leak between reads.
If the synthetic worker exits abnormally, Control Fixture runs those same
pixels directly through the native models and reports the current stage
and call stack on a crash. The original test still fails. This diagnostic
uses no debugger or phone connection.

Build with `./scripts/build.sh`, then run the following in a shell from
the checkout on an Apple silicon Mac. The optional integration test uses
Control Fixture to generate a synthetic portrait list with Chinese,
English, Japanese and accented Latin labels, a row edit and a scroll.
It checks the reported model, compute policy and separate memory peaks.
The 30 FPS scene includes three
seconds of movement and the 60 FPS scene includes twelve. It streams HEVC
into the built CLI through a private test socket. It checks English and
Chinese labels visible only during the long scroll, measures discovery
delays for 35 passing rows and checks motion estimates against the rendered position, then verifies
rejection of an obsolete selection and a
single receipt for the current selection against that same test socket.
A separate recovery case suspends and then terminates test workers during
playback. It checks that the video advances, stale input is rejected and
recognition resumes on a new picture within the same display generation.
It needs no device, real profile or pairing. The process measurements
exclude the generator and the phone transport.

The 30 FPS run also checks Local Execution with a changing list. A goal
must find a row through the live model, tap its actual location once
and confirm the new page. The test feeds only synthetic media to Control.

~~~sh
source .build/build-env.sh
GOWORK="$workspace_file" GOCACHE="$cache_directory/go-build" GOMODCACHE="$cache_directory/go-mod" \
  LYO_NODUS_IOS_OTA_TEST_VIDEO=1 "$go_binary" test -v -count=1 -run '^TestLiveVideo$' ./cmd/lyo-nodus-ios-ota
~~~

### Interactive simulator check

Control Fixture can run the built Control client against a booted
iPhone simulator on the development Mac. This opt-in test requires
[AXe 2.3.0](https://github.com/cameroncooke/AXe/releases/tag/v2.3.0)
on the path. Start the simulator and open the intended test page first.
After `./scripts/build.sh`, compile the test binary and run it directly
to keep interactive standard input available.

~~~sh
source .build/build-env.sh
GOWORK="$workspace_file" GOCACHE="$cache_directory/go-build" \
  GOMODCACHE="$cache_directory/go-mod" "$go_binary" test -c \
  -o .build/control-fixture.test ./cmd/lyo-nodus-ios-ota
LYO_NODUS_IOS_OTA_SIMULATOR="$SIMULATOR_UDID" \
  .build/control-fixture.test -test.run '^TestControlFixtureSimulator$'
~~~

Use an explicit booted simulator UUID. The test checks membership in
CoreSimulator before starting capture or accepting input. It binds to
one portrait screen, streams it into VideoToolbox and connects the
candidate CLI to a private temporary socket. It runs Local Execution
with text feedback. Select each action or goal from the current view.
The simulator transport accepts taps, swipes, explicit launches by
bundle identifier and stop. Test a launch with a visual expectation.
Native process assertions require the paired Mac. No keyboard
attachment, clipboard, phone profile, network listener or saved sequence
is used. The test writes gesture kind and simulator round-trip time to
standard error without recording the target, keys or screen. This time
is included in `response_ms`. Simulator latency excludes physical
wireless transport. Use the same capture and gesture settings for both
sides of a comparison.

## Visual operations

Use exact visible text with surrounding whitespace removed. Matching ignores
case and repeated spaces. Coordinates are normalized from the top left. A
reading contains the generation, frame number, reception time, dimensions
and items with labels, confidence and bounds. Control lists the on-demand
and live language sets separately during a check.
Developer identifiers and normalized points do not depend on locale. Recognition uses the latest frame and never queues
a video backlog. Watch emits changes and does not write images.

| Method | Parameters |
| --- | --- |
| `read` | No arguments. Live mode rechecks the last settled result against current pixels. During a change it returns `stale_screen`. |
| `find` | `text` returns all matching observations, including duplicates. |
| `wait` | `text` and optional `timeout_ms` wait for a unique match. |
| `tap` | One `text` or one `point` such as `[0.5,0.4]`. Include `revision` in live mode. |
| `swipe` | `from`, `to` and `duration_ms` use the same bounds as Swipe. Include `revision` in live mode. |
| `stats` | Live mode only. No arguments. |
| `track` | Live mode only. Set `text` to follow one label or omit it to stop tracking. |
| `frame` | `output` is a new absolute PNG path on this Mac. Video exports use the decoded frame at full resolution, with [local PNG encoding](remote-capture.md#video). |
| `stop` | No arguments. Release this client. |

For a tap or swipe add `expect` with a text selector and optional
`timeout_ms` on the action. Verification waits up to five seconds by
default, or 100 through 15000 milliseconds when specified. If the target
was already present, the requested transition is ambiguous. Do not act.
An unverified input remains `sent`. A lost response or verification timeout
returns `unknown`. A rejected request is `not_sent`. Only `done` with
`verified` confirms the requested postcondition. Use a distinct string or
integer ID per request. The interactive client accepts up to 4096 requests
and 64 KiB per request. It emits a `ready` notification on the first
decoded frame. The terminal can contain private screen contents. Pipe it
only to a trusted local consumer.

## Launch and verify

Use `launch` inside either terminal Control session. The only launch
argument is an installed bundle identifier. The app service opens the
app without terminating an existing process. The Mac accepts no shell
command, environment, launch arguments or file path in this request.

~~~json
{"jsonrpc":"2.0","id":1,"method":"launch","params":{"bundle_identifier":"dev.lyo.control-fixture","expect":{"identifier":"position"},"timeout_ms":5000}}
~~~

Without an expectation, `sent` confirms the launch service replied. To
verify readiness, supply one native label or identifier, optionally with
its role. Control checks that the foreground process belongs to this
launch and the expected control appears exactly once. A running app can
already show that control. A timeout never sends another launch. Check
the current page if delivery or verification is uncertain. Use Sample
separately for process metrics.

Launching clears the previous page's rectangular focus and keyboard
decision. In feedback mode a visual `expect` with `text` waits for
a unique visible label on a new picture. Use it only for a label missing
from the previous page. This verifies a visible transition, without a
foreground process assertion. Inspect the returned page before acting.

## Live pointer

The interactive terminal, local browser, VNC and Mac preview support
one continuous contact. Press to touch immediately. Move to follow a
curved path or hold still for a long press. Release to lift. There is no
second playback pass. While the contact is active, only its continuation
or stopping is allowed. Wait for a receipt between terminal requests.

~~~json
{"jsonrpc":"2.0","id":1,"method":"touch.down","params":{"point":[0.5,0.7]}}
{"jsonrpc":"2.0","id":2,"method":"touch.move","params":{"point":[0.4,0.5]}}
{"jsonrpc":"2.0","id":3,"method":"touch.up","params":{"point":[0.4,0.3]}}
~~~

These calls report dispatch. Check the resulting screen independently.
An interrupted stroke may already have had an effect. Closing the
client, timing out at ten seconds or losing the connection ends the
contact. Release and reset are attempted while the transport is still
available. Use `swipe` when the path and duration are known beforehand.

## Local browser

Open a visual session from the paired Mac.

~~~sh
"$OTA" control --profile "$profile" --web --duration 10m
~~~

Open the private URL printed to your terminal in a browser on that Mac.
Do not log or share it. One tab can claim the session. The viewer removes
the key from its location before connecting. Stop, closing the tab,
loss of the connection or the time limit ends the session. A reload needs
a new session. There is no daemon web listener.

Tap or drag on the live display, use Home or the volume controls, and
inspect the current screen using Text or Controls. The inspector refreshes
only on request. While Vision reads text, input remains available. Acting
before a previous text inspection finishes discards that reading. Its results do not become reusable touch coordinates.
With `--clipboard`, Insert pastes plain text at the current verified
insertion point. It does not press Return. No clipboard reading, frame
export or Mac command execution is exposed to the browser. Keep the
terminal interface for scripted actions with postconditions.

The viewer shows the latest available portrait frame with a long edge
of up to 1600 pixels. Recognition and PNG export still use the full
source. The action readout shows the time to
receive an action receipt on this Mac. One frame can be in transit.
An unchanged display can stop producing frames. Keep a separate timestamp
for an RTCP sender report confirming that the phone sent no more packets
since a complete picture. It must come from that track, advance the
sender clock and match the packet count exactly. Any unaccounted changes
or stale evidence block input. This never rewrites frame times or proves
an action completed. An idle pairing carries no media or video feedback.
Late pictures are skipped. Input on an old or changed screen is refused.
Read-only inspection uses the latest image and can resample when a
layout transition would invalidate a reading.
An acknowledgement alone does not establish an app-side result.

## Local VNC

Run `"$OTA" control --profile "$profile" --vnc --duration 10m` on
the paired Mac. Open the printed `socket` path with a viewer supporting
Unix sockets, such as [TigerVNC](https://tigervnc.org/doc/vncviewer.html)
using `vncviewer /path/from/the/terminal`. A browser needs no VNC client.
One connection from the same Mac user can attach. Closing the viewer or
reaching the session limit removes the socket. Never forward the socket
onto a network. Access control comes from the file permissions and peer
identity. The local protocol does not prompt for another password.

Use the primary mouse button for taps and drags. With `--keyboard`,
printable US keys and editing keys go through the same focused-field
checks as terminal Control. The viewer has no clipboard integration.
The terminal reports action receipts without coordinates or typed text.
Raw and Tight JPEG viewers are supported in portrait. RFB delivers
framebuffer updates on request. It cannot report when the viewer has
actually put a frame on its display. A changed or stale source blocks
input. Use a visual or native postcondition for scripted verification.

## System audio

Use `--audio` with a visual interactive session to play iPhone **system
output** through the paired Mac. AudioToolbox uses the 48 kHz stereo
AAC-ELD format with 480 samples per packet directly. A raw four-byte
AudioSpecificConfig is invalid as a converter cookie on this Mac. For example, run
`"$OTA" control --profile "$profile" --web --audio --duration 2m`.
Audio starts with the terminal command. A browser tab controls the display.
The sound is rendered by the Mac process, so the browser mute button does
not stop it. Stop Control to end both. Choose a suitable Mac output first.

Audio is off by default. There is no microphone request, file recording,
network audio listener or audio delivery to the browser. A silent phone
can send no audio packets. When enabled, the command reports aggregate
packet, decoded, signal and playback counts at the end. A signal buffer
includes a sample above one percent of full scale. These confirm processing
on the Mac. Actual audibility depends on device settings and content.

## Independent native control

Run `"$OTA" control --profile "$profile" --native --duration 5m` for
the same standard-input protocol without a display stream. The Mac opens
the paired touch service and takes the same exclusive lease. Read, tree,
find, wait, tap, swipe and stop are available. Read returns the accessibility
tree in this mode. Use a label or an identifier for named controls. Pixel
text selectors with automatic taps require the visual session. A coordinate
tap goes directly to the current touchscreen. Only use coordinates on a
known target. A sent receipt is still distinct from a checked result.

For example, every request below runs without XCTest. IDs are examples
for the disposable test screen.

~~~json
{"jsonrpc":"2.0","id":1,"method":"find","params":{"identifier":"first"}}
{"jsonrpc":"2.0","id":2,"method":"tap","params":{"identifier":"first","expect":{"label":"First 1"}}}
{"jsonrpc":"2.0","id":3,"method":"stop"}
~~~

### Reuse the verified tree

With `control --native --feedback tree`, the ready message names the feedback
format. Request the first tree with `read`. When an action with a native
`expect` succeeds, `result.evidence` contains its unique match and `result.tree`
contains the tree that proved it, including the same generation and receipt
time. Launch also requires the expected foreground process. A missing match,
ambiguous result, stale read or uncertain receipt cannot supply a verified
tree. A plain read, find or wait keeps its usual shape. No image is requested
by this option. A later named action always resolves its target again.

### One image without display sharing

Inside a native session request a still picture explicitly. The following
requests use the existing control lease even when iOS cannot start
continuous display sharing. The first returns recognized text and boxes.
Only the second saves an owner-only PNG. Choose a new absolute path.

~~~json
{"jsonrpc":"2.0","id":10,"method":"read","params":{"source":"vision"}}
{"jsonrpc":"2.0","id":11,"method":"frame","params":{"output":"/private/tmp/ios-ota-current.png"}}
~~~

No screenshot is taken until requested. Inspect the image time before
deciding to send input. One image can be older than the current UI and
cannot prove a later result. A protected surface can be blank or refuse
capture. Do not record sensitive screens. Native controls remain available
when a screenshot cannot be obtained.

Use `--tree` for a single noninteractive read without opening touch. Use
`--watch` for a continuous stream of changes in the visible text. These
modes do not automatically switch when another service is unavailable.

## Accessibility

`control --tree` reads native controls once without opening a video stream.
Use the `tree` method inside a visual session. Request a current native control
with `identifier` or `label` in place of `text` in find, wait, tap or expect.
An optional `role` narrows an accessibility query. Identifier matching is
case-sensitive. Labels use the same exact text rules as Vision. For example,

~~~json
{"jsonrpc":"2.0","id":5,"method":"find","params":{"label":"Voice","role":"button"}}
~~~

An interactive session reuses the display metadata and accessibility
connections until it closes. The next read can query the same process
root only after another foreground hit. Confirm the returned root identity
and inspect the display in parallel. A changed orientation discards the
observation. A one-shot query releases them on return.
Every read still requests a fresh snapshot. Closing either channel
invalidates its outstanding request. No response can transfer to a new one. Resolve the display in
logical points. Ask the phone which application owns a point in its content
area, obtain its current root, request a bounded descendant snapshot and
check that the same application still owns that point. Match replies to the
request and root. Ignore asynchronous notifications and reject incomplete
snapshots. Do not reuse an old observation after acting. Limit the
output to visible, reachable controls with normalized bounds. Keep the
control hierarchy using per-reading indexes. No raw device archive, process
ID, field value or password content enters the reply. A disabled, password
or ambiguous target cannot receive a selector-based tap. Compare screen
geometry and visible pixels with the observation before sending a gesture.
Return a clear failure when the service is absent, the frame and tree do
not describe the same portrait screen, or the response times out.
The direct service depends on iOS version and the developer image.
UI tests remain the authority for application assertions.

## External keyboard, buttons and clipboard

The hardware key and clipboard methods below apply outside feedback sessions.

Add `--clipboard` to a Control session only when the operator needs text
transfer. Clipboard access is off otherwise. Use `--keyboard` to attach the phone's temporary hardware keyboard at
session start when typing is expected. Without this flag, live mode
rejects `key` and `type` with `keyboard_disabled`. Other interactive
modes can attach the keyboard on the first key or paste. This can hide
the on-screen keyboard. Control reuses the
attachment for subsequent keys, checks current focus before each write
and releases the keyboard on exit. A foreground sheet can hide unrelated
controls. Full-tree reads and named actions still reject incomplete trees.
For input the Mac asks for the current application's first responder,
requires a unique visible editable object owned by that process, then
checks its identity by a fresh hit test and a read of its live attributes.
The first and subsequent writes use the same final checks.
During consecutive edits the Mac
retains only a local reference to the verified first responder. Use its center only for a read-only hit test. Require the same
object before sending a new query. Batch replies can omit the associated
object. Keep only one request outstanding, reject conflicting identifiers
and retire the channel on timeout. Check current traits,
identity, visibility and editing state. A changed or ambiguous target
stops the operation. The next inspection returns a new observation. No background clipboard polling or
keyboard survives a session. Text entry and submission remain separate.
Allow the first key to finish attachment before measuring sustained rates.

| Method | Required parameters | Scope |
| --- | --- | --- |
| `button` | `name` | Home, volume up, volume down, lock, action or camera control. Use `home`, `volume-up`, `volume-down`, `lock`, `action` or `camera`. |
| `key` | `name` | A printable US keyboard key, `backspace`, `space`, `tab`, `return`, `escape`, `left`, `right`, `up` or `down`. The iPhone keyboard layout determines the result. |
| `type` | `value` | Insert Unicode text using a temporary phone clipboard change and a paste event. Requires `--clipboard`. |
| `clipboard.read` | None | Read plain text only on explicit request. Requires `--clipboard`. |
| `clipboard.write` | `value` | Intentionally replace the phone clipboard with plain text. Requires `--clipboard`. |

Before a key or paste, verify a single ordinary focused field over the
paired accessibility service. Optionally bind `identifier` to that field.
Reject password fields, unavailable focus and disabled targets. Use
`expect` to check a visible result. No method performs passcode entry,
dismisses consent or retries a press after a partial response.
No text goes on the process command line. Each value is limited to
8192 UTF-8 bytes.

Typing preserves bounded clipboard items with their original inline
representations. If an item cannot be saved, leave it untouched and
decline the paste. Verify the temporary text before pressing paste. Only
restore while the temporary copy is still current. Report restoration
separately from input dispatch. A competing clipboard change must win.
Do not use this feature for sensitive data. Neither the installed daemon
nor local history automatically saves text or contents from the clipboard.

## Physical test

Use the optional Control Fixture (`control-fixture`) target in
[the test project](../testing/project.yml) for an isolated physical test.
It has two identically labeled buttons with distinct identifiers, a reorder
button, a throwaway text field and a secure field. It displays the current path reported by
Network.framework to distinguish Wi-Fi, cellular, mixed and other paths.
This is an observation, never a network switch. A VPN can obscure the
underlying interface. The fixture makes no outgoing requests, reads no
network names and stores no data. Build the test scheme on a signing Mac. Confirm that the
fixture is absent before installing it. Exercise identification, reordered
controls, timing and disposable multilingual text in this target only.
Do not enter anything into the secure field. Remove the fixture at the end.
This target is not part of the bridge or its installation.

### Chat rehearsal

Control Fixture 1.4.0 (5) has a disposable composer. Its Send control
only appends text in local memory. Use `draft` to select the ordinary
field. Type a unique message, check the echo and enabled `send` control,
tap it once, then check for the new message, one increment in the local
count and a cleared draft. Repeated text or an interrupted result needs
inspection before taking any new action. The fixture has no real recipient
or social account. An input test never authorizes live messaging.

### Display conflicts

If iOS returns CoreDevice 9022 during screen sharing, leave the user's
camera and microphone alone. Use ordinary Live or direct native control.
Web, VNC, explicit streams and video capture still require display sharing.
Display shutdown only targets this client's media identifiers and checks
the current session list. Treat an uncertain stop as unconfirmed. A new
view does not stop streams owned by another Mac.

### Live pointer rehearsal

Start on the center of `position`, move right, pause and return to
the center before lifting. The fixture reports its current value and
peak in `progress`. A peak above the final value distinguishes a real
intermediate change from a tap at the final position. It also reports
whether the slider is still tracking after the client disconnects.

### Audio rehearsal

The same fixture includes a Tone button. It synthesizes one quiet local
tone on demand and updates its label after playback finishes. The test
uses a short media playback session. It does not change volume. Verify that an idle session can receive the tone after
more than 20 seconds of silence. Close Control and check the audio counts.
No music library or microphone access is required.

## Integration references

- [Gander](https://github.com/Omni-Interaction-Gander/Omni-Interaction-Agent/blob/main/gander_runtime/gander_runtime/screen.py)
  separates incoming pictures from inference. [Mobile Agent](https://github.com/gesposito/mobile-agent/tree/main/crates/mirror)
  keeps live interface state and rejects obsolete references. Control uses
  the existing local decoder and Apple Vision for these responsibilities.
- [ipb](https://github.com/ipbtools/ipb/blob/8c227a10710dad479852aa0203de729fed57471b/Sources/ipb_ax.py)
  demonstrates foreground selection and direct application snapshots on
  iOS 27. Application snapshots and touch commands have independent receipts.

- [iphone-cli](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/README.md)
  uses USB or LAN lockdown as well as a verified RemotePairing route over VPN.
  Its [route selection](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/device/conn.rs#L438-L472)
  gives the local path a four-second preference. The VPN route
  [holds the pairing control connection](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/device/remote.rs#L121-L154).
  The [default idle limits](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/config.rs#L47-L72)
  are 120 seconds for input and 1800 seconds for the daemon.
  [Exit depends on idle time and recording state](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/daemon.rs#L251-L276).
  Both tools can keep a tunnel across commands. iOS OTA dedicates a
  long-running daemon to the configured Tailnet endpoint. It has no route race
  or second pairing identity. A network change underneath Tailscale does not
  by itself change the authenticated Apple session.
- [pymobiledevice3](https://github.com/doronz88/pymobiledevice3/blob/0af81160865d83183f396486148347a02a9b7983/docs/guides/screen-mirroring.md)
  demonstrates display, keyboard, buttons, audio and clipboard workflows with
  browser and VNC viewers. Keep optional data sharing off by default.
- [DeviceKit iOS](https://github.com/mobile-next/devicekit-ios/blob/cba819da62999a3b760cba0dd11f91a0f9a6e164/README.md)
  demonstrates structured commands and visual inspection through a signed
  runner. iOS OTA owns its JSON-RPC interface on the Mac and keeps its
  [signed tests](remote-capture.md#targeting-app-controls) for test cases.
- [Vision](https://developer.apple.com/documentation/vision/vnrecognizetextrequest)
  supplies on-device text recognition on the Mac. No other screen reader,
  command server or external model is required.

Treat repository feature lists as references. Report physical testing of
individual functions separately from source and fixture tests.
