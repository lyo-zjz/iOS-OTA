# iOS OTA

<img src="design/Assets.xcassets/AppIcon.appiconset/ios-ota.png" width="88" height="88" alt="iOS OTA">

**Control a paired iPhone from a Mac across networks.** Start a session on Wi-Fi. Once it’s active, the Mac can stay home while the iPhone switches to 5G. An agent can read the screen, operate the phone and verify the result. The same connection supports signed app installs, XCTest and live diagnostics.

[Setup](#setup) · [Virtual location](#virtual-location) · [Control modes](#control-modes) · [Local Execution](#local-execution) · [Command examples](#command-examples) · [中文](#中文)

[Watch two real iPhone demos](https://lyo-zjz.github.io/projects/ios-ota/). In one, an agent installs Instagram from the App Store over cellular. In the other, it opens Calculator from Control Center and calculates the volume of a cone.

## Control modes

[Control 2.26.0](docs/control.md) runs on the Mac. Choose one interactive session at a time.
Live uses periodic screenshots by default to keep the iPhone microphone available.
Reserve `--live --stream` for continuous video while the camera and microphone are idle.

| Mode | Flags | When to use it |
| --- | --- | --- |
| [Live](docs/control.md#live-observation) | `--live` | Watch the screen change and decide each gesture from the latest frame. |
| [Native](docs/control.md#independent-native-control) | `--native` | Find controls by accessibility identifier or label, optionally narrowing by role. No video stream is needed. |
| [Local Execution](#local-execution) | `--live --local-execution` | Give the Mac one goal. It checks fresh screen evidence after each gesture and returns the result in one reply. |

Live recognizes text on the Mac with PP-OCRv6 Small, using the Neural Engine on supported hardware. Add [`--feedback text` or `--feedback image`](docs/control.md#feedback-for-agents) to receive the next view with each action. You can also [focus on a heading and control](docs/control.md#focus-on-controls) when other parts of the screen keep changing.

In feedback sessions, the Mac can [type on the visible iPhone keyboard](docs/control.md#phone-keyboard). For Pinyin input it checks the candidate and draft before continuing to the next word. Sending is a separate action.

## Local Execution

After [setup](#setup), start an interactive session. Send one request at a time and keep standard input open until the reply arrives.

```sh
"$OTA" control --profile "$profile" --live --local-execution
```

| Goal | What the Mac verifies |
| --- | --- |
| `locate` | Finds one exact label in the list and stops without tapping it. |
| `open` | Finds the row, taps once and checks for a new destination label specified by `expect`. |
| `adjust` | Reads a label such as `Size 2` and checks that each tap changes the value by one unit toward the goal. |
| [`navigate`](docs/control.md#batch-and-streaming-navigation) | Follows a known menu path, verifying each new heading. Accepts a batch or streamed decisions. |

For example, on the **Select Region** screen, find **Canada** without changing the region. Check that the heading is unique in `ready.params.view` or the latest `read` result. Replace `3` with the revision from that view and send this JSON-RPC request as one line.

```json
{"jsonrpc":"2.0","id":1,"method":"locate","params":{"revision":3,"anchor":"Select Region","text":"Canada","direction":"down","max_swipes":5}}
```

The Mac stops if the heading moves, the target is ambiguous, scrolling stops making progress or the goal reaches its limit. Check `result.verified` before continuing. If a receipt is uncertain, read the screen again before deciding what to do. [See all goal parameters and examples](docs/control.md#local-execution).

## What the bridge provides

| Capability | What comes back from the phone |
| --- | --- |
| Install and verify | Xcode builds and signs a device `.app`. The bridge checks the signature, installs it, then reads back the bundle ID, version and build. All three must match. |
| Run native tests | Run selected XCTest methods, a whole bundle, or an Xcode-generated `.xctestrun` plan against installed test products. The Mac receives JSON and JUnit results, the runner log and test attachments. |
| [Video](docs/remote-capture.md#video) | Receive the paired iPhone display and send gestures while watching it. Use the preview, the terminal or the [local browser view](docs/control.md#local-browser) while the session is open. |
| See and interact | Capture a full-resolution PNG and [swipe directly](docs/remote-capture.md#swipe) on iOS 27 using the active tunnel. The direct command requires no test runner. Control reads the current screen on the Mac. The older interactive demos used a signed runner. |
| Target app controls | [Inspect controls, tap or type by accessibility ID, and check the resulting state](docs/remote-capture.md#targeting-app-controls) through the signed XCTest runner. |
| Diagnose live behavior | Sample CPU and physical memory for a running app by PID. FPS and network observations are device-wide. The JSON stream ends with a summary of coverage and dropped samples. |
| Test location-aware apps | Set a simulated system location through the host and restore the phone’s normal location from the same service. |

## How the connection works

The Mac verifies the paired iPhone and maintains an authenticated Apple RemotePairing tunnel. The CLI talks to the macOS daemon through a Unix socket accessible only to its owner. Each Mac maintains its own session.

- **Connect.** Keep the iPhone on Wi-Fi and both devices on the same Tailscale network. After initial pairing, the Mac and iPhone can be on different Wi-Fi networks.
- **Switch to cellular.** Wait for `status` to report `active`. Compare the session ID before and after the switch to confirm the same tunnel survived.
- **Recover.** If the tunnel closes and the iPhone stops accepting new RemotePairing connections, reconnect the phone to Wi-Fi. The daemon retries automatically. A fresh connection over cellular alone is not guaranteed.

[Check session health](docs/control.md#connection-lifetime) with `doctor`. An existing session can still work when the phone no longer accepts new connections.

## Setup

Use an Apple silicon Mac with Xcode and its command-line tools, including `coremlcompiler`. Enable Developer Mode on the iPhone and set up Tailscale on both devices. For interactive Control, use an unlocked iPhone in portrait on iOS 27 with the developer image available. Building your own apps and test runners requires a development signing identity.

1. Build the CLI and prepare the [local OCR models](docs/control.md#live-observation). Run these commands in the same shell.

   ```sh
   git clone https://github.com/lyo-zjz/iOS-OTA.git
   cd iOS-OTA
   ./scripts/build.sh
   . ./.build/build-env.sh
   OTA="$candidate_binary"
   "$OTA" version
   "$OTA" control --prepare
   ```

2. Use an existing trusted RemotePairing record for this Mac and iPhone, or create one using the first-time pairing instructions below. Keep the record private.

   <details>
   <summary>First-time pairing</summary>

   With the unlocked phone and Mac on the same local network, install `pymobiledevice3==11.12.4` into an isolated Python environment. Run this in that environment, choose **iOS OTA** in the phone’s Paired Macs settings, and complete the code confirmation on the phone.

   ```python
   import asyncio
   import os
   import subprocess
   import uuid
   from pymobiledevice3.remote.tunnel_service import PairableHostInfo, serve_pairable_host

   os.umask(0o077)

   async def pair():
       host = PairableHostInfo(
           name="iOS OTA",
           model=subprocess.check_output(["sysctl", "-n", "hw.model"], text=True).strip(),
           identifier=str(uuid.uuid4()).upper(),
       )
       result = await serve_pairable_host(host, timeout=240, pin_callback=print)
       print(result.peer_device.udid, result.record_path)

   asyncio.run(pair())
   ```

   Use the returned device identifier and record path below. Reuse the record on subsequent connections.

   For a second Mac, use its own pairing and select the host explicitly.
   Settings can show a single iOS OTA row for two working bridges.
   [Verify both Macs independently](docs/architecture.md#independent-mac-bridges)
   before changing any pairings.
   </details>

3. Set the phone’s pairing identifier, Tailscale IP and absolute pairing record path in your shell, then configure the bridge.

   ```sh
   profile="$HOME/Library/Application Support/iOS OTA/iphone.json"
   "$OTA" configure --profile "$profile" --device-label "Development iPhone" \
     --remote-identifier "$PAIRING_ID" --target-tailnet-ip "$PHONE_TAILNET_IP" \
     --pair-record "$PAIR_RECORD"
   "$OTA" serve --profile "$profile"
   ```

4. Leave the daemon running. In a second terminal, set `OTA` and `profile` to the same paths. Wait for `status` to report `active` before checking the session and control services.

   ```sh
   "$OTA" status --profile "$profile"
   "$OTA" doctor --profile "$profile"
   "$OTA" control --profile "$profile" --check
   ```

For a persistent background service, stop the foreground daemon, run `./scripts/install.sh` and use the executable path printed by the installer to run `launch-agent install --profile "$profile"`.

## Virtual location

Lyo Nodus iOS OTA 2.23.0 includes location simulation for development
on a paired iPhone. Use the same release for the CLI and running daemon.
Complete [Setup](#setup) and confirm Developer Mode and device services
are ready. The local commands use your Mac's private socket. They work
without a separate iPhone app or a location listener.

```sh
"$OTA" location status --profile "$profile"
"$OTA" location set --profile "$profile" --latitude 49.8951 --longitude -97.1384
"$OTA" location status --profile "$profile"
"$OTA" location restore --profile "$profile"
```

A set affects the paired phone's system location. The command queues the
change. Check for `active` and verify a fresh simulated reading in your app.
The daemon keeps the target after the CLI exits and reapplies it when the
phone reconnects. Restore on the same Mac and wait for `idle`, then verify
a fresh normal reading. Only one Mac should set a target for a phone at a time.
If a command times out, read status before deciding what to do next.

For a phone app, optionally provision a dedicated HTTPS endpoint **before**
starting the daemon. Use the Mac's own Tailnet IPv4 address. Choose a new,
private output path and import the document on the intended phone only.

```sh
"$OTA" configure-location --profile "$profile" --listen "$MAC_TAILNET_IP:61443" --output "$CONNECTION_FILE"
```

For an existing listener, use `"$OTA" location export --profile "$profile" --output "$NEW_FILE"`
to create a new copy without changing credentials. Protect the document like
a password. Never commit it. Pin the exported certificate and send the bearer
token only to that endpoint. See [location ownership and the HTTP interface](docs/architecture.md#ios-ota-location-extension-and-naming).

## Command examples

Run these against an active bridge. Substitute your own signed build, bundle ID and installed test products. Use a new output path for each capture or test run.

```sh
"$OTA" install --profile "$profile" ./YourApp.app
"$OTA" app-read --profile "$profile" com.example.YourApp

"$OTA" screenshot --profile "$profile" --output "$PWD/screen.png"
"$OTA" control --profile "$profile" --check
# Open one of these interfaces at a time. Stop a viewer before the next command.
"$OTA" control --profile "$profile" --live
"$OTA" control --profile "$profile" --live --feedback text
"$OTA" control --profile "$profile" --live --local-execution
"$OTA" control --profile "$profile" --web
"$OTA" control --profile "$profile" --native
"$OTA" video --profile "$profile" --check
"$OTA" swipe --profile "$profile" --check
# After confirming the current page, drag downward in portrait.
"$OTA" swipe --profile "$profile" --from 0.50,0.32 --to 0.50,0.70 --duration 600ms
"$OTA" run-tests --profile "$profile" --xctestrun ./YourApp.xctestrun \
  --output "$PWD/test-results"

"$OTA" sample --profile "$profile" --metric process \
  --app-id com.example.YourApp --duration 30s
```

For development, run `./scripts/test.sh` on an Apple-silicon Mac. It checks the
build, runs the test suite, checks for data races, performs static analysis
and verifies bilingual text recognition without using a phone. [Architecture](docs/architecture.md) · [Capture, XCTest and diagnostics](docs/remote-capture.md) · [License](LICENSE)

[Launch and verify an app](docs/control.md#launch-and-verify) in the same
session used for gestures, text entry and inspections. This avoids launching
a diagnostic sampler just to open an app.

## 中文

**iOS OTA 让 Mac 跨网络控制已配对的 iPhone。** Mac 可以留在家里，iPhone 建立连接后可切到 5G。Agent 能读屏、操作并确认结果，也能复用这条连接安装已签名的 App、运行 XCTest 和查看性能数据。

[查看真机演示](https://lyo-zjz.github.io/projects/ios-ota/) · [安装与配对](#setup) · [命令示例](#command-examples) · [Control 2.26.0](docs/control.md)

### 虚拟定位

从 2.23.0 开始，配对完成后可在 Mac 直接使用 `location status`、`location set`
和 `location restore`。无需 Viarc 或额外网络端口。设置会影响整台手机，退出命令后仍然有效。
测试结束后请在同一台 Mac 恢复，并在手机上核实新的定位读数。
[命令示例和可选 HTTPS 接口](#virtual-location)

### 三种控制模式

| 模式 | 启动参数 | 适用场景 |
| --- | --- | --- |
| [Live](docs/control.md#live-observation) | `--live` | 默认定期读取屏幕截图，保留 iPhone 麦克风。只在麦克风和相机空闲且需要连续视频时加 `--stream`。 |
| [Native](docs/control.md#independent-native-control) | `--native` | 按辅助功能标识符或标签查找控件，可用角色进一步筛选，无需开启视频。 |
| [Local Execution](#local-execution) | `--live --local-execution` | Agent 给出目标，Mac 每操作一步就用新画面核验，完成或停止后统一返回结果。 |

在 [Local Execution 示例](#local-execution) 中，`locate` 会沿列表向下查找 Canada，最多滑动五次。找到后就停下，不更改地区。使用 `open` 时，Mac 会点按目标一次，并核对新页面是否出现指定文字。`adjust` 适用于带整数读数的控件，每次只调整一个单位，再核对新值。使用 [`navigate`](docs/control.md#batch-and-streaming-navigation) 可以一次提交已知菜单路径，也可以分段传入。Mac 逐页确认标题后再进入下一级。

请求中的 `revision` 取自最近一次返回的画面，`anchor` 填当前页面上唯一可见的标题。遇到重名、标题移动、列表不再前进或达到上限时，Mac 会停止。先检查 `result.verified`，回执不明时重新读屏，避免重复操作。

### 跨网连接与输入

首次配对时，解锁 iPhone 并让它与 Mac 处于同一局域网。配对后，两台设备可使用不同的 Wi-Fi，但都要接入同一 Tailscale 网络。等 `status` 显示 `active` 后再切换蜂窝网络。切换前后对比会话 ID，可以确认原连接是否保持。

如果连接彻底断开，且 iPhone 不再接受新的 RemotePairing 连接，请让手机重新接入 Wi-Fi。Mac 会自动重试。仅靠蜂窝网络无法保证从零建连。

Mac 用 PP-OCRv6 Small 在本地识别画面文字。实时模式可加 `--feedback text` 或 `--feedback image`，随操作回执获取文字或图片。反馈模式支持[直接点按 iPhone 屏幕键盘](docs/control.md#phone-keyboard)，输入拼音时逐词核对候选和草稿，发送单独执行。

手动操作时，可以在 [Mac 本机浏览器](docs/control.md#local-browser)查看和控制手机，也可以用 [Video](docs/remote-capture.md#video) 打开预览。iOS 27 支持通过当前隧道[直接滑动](docs/remote-capture.md#swipe)，无需启动 XCTest。使用摄像头或麦克风前，请先结束画面共享。

在实时会话中发送 `stats`，可用 `video.lost_packets` 和 `video.skipped_frames` 查看传输情况，用 `decoded` 和 `hardware_decode` 确认解码情况。`discarded` 和 `failed` 只统计文字识别。

<!-- Documentation revision: 1.16.0 -->
