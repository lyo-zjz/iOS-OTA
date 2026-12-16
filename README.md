# iOS OTA

<img src="design/Assets.xcassets/AppIcon.appiconset/ios-ota.png" width="88" height="88" alt="iOS OTA">

iOS OTA keeps a persistent remote-control channel open between a Mac and a paired iPhone over a private network. Through that channel an agent can directly control the real phone: read its screen, choose where to tap or swipe, and see the result before deciding what to do next. The same connection carries signed app installs, native tests and live diagnostics.

In one physical-device demo an agent installed Instagram from the App Store over cellular. In another it opened Calculator from Control Center and used the screen returned after each gesture to work out the volume of a cone. [Watch both physical-device demos](https://lyo-zjz.github.io/projects/ios-ota/).

[Setup](#setup) · [Command examples](#command-examples) · [中文](#中文)

## What the bridge provides

[Control 2.22.0](docs/control.md) gives an agent three ways to operate a paired iPhone.
They share one authenticated connection. Choose one interactive session at a time.

| Mode | Use it for |
| --- | --- |
| Live (`--live`) | Inspect the moving picture and choose each action. |
| Native (`--native`) | Address controls by identifier, label or role without streaming the display. |
| [Local Execution](docs/control.md#local-execution) (`--live --local-execution`) | Give the Mac one bounded goal. It checks the visible heading and new screen after each gesture, and returns the outcome and final view. |

[Control](docs/control.md) runs on your Mac. Receive [live screen changes](docs/control.md#live-observation)
while controlling the phone over a single agent connection. Interact with a [live browser
view](docs/control.md#local-browser), inspect accessible controls without
video, or use Vision for on-demand reads. Control can return the
[next screen with an action](docs/control.md#feedback-for-agents) as compact
text or a scaled image. Feedback sessions also support
[typing on the visible iPhone keyboard](docs/control.md#phone-keyboard)
with a fresh screen check between touches. Enter multiple Pinyin words
in one request, checking the exact candidate and draft as you go.
Submission stays separate. [Check a heading and a named control together](docs/control.md#focus-on-controls)
when unrelated content keeps changing. Control reports wireless
receiver and decoder measurements alongside OCR in the live session.
It uses PP-OCRv6 Small
on the Mac to read and follow text in the live video, with the Apple Neural
Engine enabled on supported hardware. Compare session
IDs across network changes to distinguish a surviving connection from a new one.

| Capability | What comes back from the phone |
| --- | --- |
| Install and verify | Xcode builds and signs a device `.app`. The bridge checks the signature, installs it, then reads back the bundle ID, version and build. All three must match. |
| Run native tests | Run selected XCTest methods, a whole bundle, or an Xcode-generated `.xctestrun` plan against installed test products. The Mac receives JSON and JUnit results, the runner log and test attachments. |
| [Video](docs/remote-capture.md#video) | Receive the paired iPhone display and send gestures while watching it. A live preview and an interactive terminal mode use the same local tunnel. No continuous background capture. |
| See and interact | Capture a full-resolution PNG and [swipe directly](docs/remote-capture.md#swipe) on iOS 27 using the active tunnel. The direct command requires no test runner. Control reads the current screen on the Mac. The older interactive demos used a signed runner. |
| Target app controls | [Inspect controls, tap or type by accessibility ID, and check the resulting state](docs/remote-capture.md#targeting-app-controls) through the signed XCTest runner. |
| Diagnose live behavior | Sample CPU and physical memory for a running app by PID. FPS and network observations are device-wide. The JSON stream ends with a summary of coverage and dropped samples. |
| Test location-aware apps | Set a simulated system location through the host and restore the phone’s normal location from the same service. |

## How the connection works

A local CLI submits requests to a macOS daemon through an owner-only Unix socket. The daemon verifies the paired device and keeps one authenticated Apple RemotePairing tunnel open. Installation, XCTest and Instruments use their respective device services over that tunnel.

The first connection needs the iPhone on Wi-Fi and both devices on the same Tailscale network. Once the bridge reports `active`, the phone can switch to cellular and keep the session. If the outer tunnel is lost, reconnect the phone to Wi-Fi to establish it again.

## Setup

Use an Apple-silicon Mac with Xcode and its command line tools including
`coremlcompiler`, an iPhone with Developer Mode enabled, and Tailscale
on both devices. A development signing identity is needed to build your own apps and test runners.

1. Build the CLI from the checkout. The build downloads the pinned Go toolchain,
   applies the repository’s patch to `go-ios` and prepares the [local OCR models](docs/control.md#live-observation)
   under the runtime root. Run these commands in the same shell.

   ```sh
   git clone https://github.com/lyo-zjz/iOS-OTA.git
   cd iOS-OTA
   ./scripts/build.sh
   . ./.build/build-env.sh
   OTA="$candidate_binary"
   "$OTA" version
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
   "$OTA" doctor --profile "$profile"
   "$OTA" serve --profile "$profile"
   ```

   Leave the daemon running. In a second terminal, set `OTA` and `profile` to the same paths, then run `"$OTA" status --profile "$profile"` and wait for `active`. For a persistent background service, stop the foreground daemon, run `./scripts/install.sh`, and use the executable path printed by the installer to run `launch-agent install --profile "$profile"`.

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
pinned dependencies, runs the Go tests, race detector and `go vet`, then
checks local bilingual recognition without using a phone. [Architecture](docs/architecture.md) · [Capture, XCTest and diagnostics](docs/remote-capture.md) · [License](LICENSE)

[Launch and verify an app](docs/control.md#launch-and-verify) in the same
session used for gestures, text entry and inspections. This avoids launching
a diagnostic sampler just to open an app.

## 中文

三种控制方式共用同一条跨网连接。用 `--live` 看实时画面逐步操作，用
`--native` 直接选择系统控件。用 [Local Execution](docs/control.md#local-execution)
（`--live --local-execution`）给 Mac 一个目标，例如滚动到指定条目、打开条目并核对新页面，
或根据当前读数调到目标值。每次操作都依据新画面决定，遇到歧义或回执不明就停止。
输入沿用 iPhone 屏幕键盘，提交需要单独决定。

[Control](docs/control.md) 在 Mac 上运行命令。[`--live`](docs/control.md#live-observation) 使用本地 PP-OCRv6 Small 模型，从已解码的视频中识别文字、跟踪滚动位置，同时接收操作。支持 Apple 神经网络引擎的 Mac 会启用该硬件。首次构建需要 Xcode 的 `coremlcompiler`，运行时请保留模型目录。可通过 `control --prepare` 离线检查模型和计算配置。也可在[本机浏览器](docs/control.md#local-browser)操作手机、直接读取控件，或用 Vision 按需读屏。

在同一次实时控制中发送 `stats`，查看 `video.lost_packets` 和 `video.skipped_frames`。用 `decoded` 和 `hardware_decode` 确认解码情况。`discarded` 和 `failed` 只统计文字识别。
跨网时可比较前后两次的会话 ID，确认手机继续使用原来的连接。

[Video](docs/remote-capture.md#video) 按需接收 iPhone 的原生画面流。使用 `--preview` 在 Mac 上查看和操作，使用 `--control` 在终端读取当前帧和发送手势。使用麦克风或相机前请先结束画面共享。

iOS OTA 在私有网络上持续维持 Mac 与已配对 iPhone 之间的远程控制通道。Agent 可以通过这条通道直接操控真机：读取当前屏幕，决定点哪里、怎样滑动，再根据回传画面继续操作。安装签名应用、运行原生 XCTest 和采集实时诊断也复用同一条通道。

iOS 27 可以使用 [Swipe](docs/remote-capture.md#swipe) 在当前配对隧道上直接滑动，无需在手机上安装程序，也不调用 XCTest。坐标从屏幕左上角开始，宽、高各按 0 到 1 换算。执行前确认当前页面，执行后再用截图核实结果。

两个演示分别展示了通过 App Store 用蜂窝网络安装 Instagram，以及从控制中心打开计算器求圆锥体积。逐步交互使用单独签名的测试 runner 和 Mac 端控制器。首次建立隧道需要 iPhone 连上 Wi-Fi，连接建立后可以切换到蜂窝网络。[查看真机演示](https://lyo-zjz.github.io/projects/ios-ota/)。

实时操作时，使用 [`--live --feedback text`](docs/control.md#feedback-for-agents)
在每次操作后接收最新稳定画面的文字和坐标。判断图标、开关或选中状态时可选
`--live --feedback image`。每次只执行当前选择的动作。收到新画面后核对结果，再决定下一步。

在系统拼音键盘上，[一次输入多个词](docs/control.md#phone-keyboard)时，Mac
逐键核对新画面，选词前检查候选，继续下一个词前核对草稿。发送需要单独操作。

如果页面其他内容仍在变化，可在点击文字时指定 `anchor`，让 Mac 重新核对标题和目标控件。

<!-- Documentation revision: 1.15.0 -->
