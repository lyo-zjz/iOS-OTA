"""Compare paired-Mac clients on synthetic menus without a phone or agent."""
import argparse
import datetime
import json
from pathlib import Path
import socket
import statistics
import struct
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
PAGES = ["Settings", "General", "Keyboard", "Languages", "English", "Layout", "Details", "Finish"]


def stamp():
    return datetime.datetime.now(datetime.timezone.utc).isoformat().replace("+00:00", "Z")


def menu_frames(directory):
    exe = directory / "fixture"
    frameworks = ["Foundation", "CoreVideo", "VideoToolbox", "CoreMedia", "CoreText", "CoreGraphics"]
    flags = [arg for framework in frameworks for arg in ("-framework", framework)]
    subprocess.run(["xcrun", "clang", "-fobjc-arc", "-O2", *flags,
                    ROOT / "testing/ControlFixtureVideo.m", "-o", exe], check=True)
    data = subprocess.check_output([exe, "menu"])
    frames = []
    while data:
        size, = struct.unpack(">I", data[:4])
        assert 0 < size <= len(data) - 4
        frames.append(data[4:4+size])
        data = data[4+size:]
    assert len(frames) == len(PAGES) - 1
    return frames


def trial(binary, mode, frames):
    # This profile and socket exist only inside the private test directory.
    with tempfile.TemporaryDirectory(dir="/tmp") as tmp, socket.socket(socket.AF_UNIX) as server:
        root = Path(tmp)
        profile = root / "fixture.json"
        config = json.loads((ROOT / "config/profile.example.json").read_text())
        config["pair_record_path"] = str(root / "unused")
        profile.write_text(json.dumps(config))
        profile.chmod(0o600)
        server.bind(str(profile.with_suffix(".sock")))
        server.listen(1)
        server.settimeout(120)  # The live worker prepares Core ML before opening this socket.
        args = [binary, "control", "--profile", profile, "--live", "--local-execution", "--duration", "20s"]
        with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as cli:
            try:
                conn, _ = server.accept()
                with conn, conn.makefile("rb") as stream:
                    conn.settimeout(7)
                    result = navigate(cli, conn, stream, frames, mode)
                if cli.wait(timeout=4) != 0:
                    raise RuntimeError("Control failed on shutdown")
                return result
            finally:
                if cli.poll() is None:
                    cli.terminate()


def navigate(cli, conn, stream, frames, mode):
    def emit(event, body=b"", **fields):
        msg = dict(event=event, ok=True, generation=1, **fields)
        conn.sendall(json.dumps(msg).encode() + b"\n" + body)

    def frame(i):
        emit("video_access_unit", frames[i], frame=dict(sequence=i+1, codec="hevc", bytes=len(frames[i]),
             received_at=stamp(), key=i == 0, rtp_timestamp=i*3000))

    def request(i, name, **params):
        msg = dict(jsonrpc="2.0", id=i, method=name, params=params)
        cli.stdin.write(json.dumps(msg) + "\n")
        cli.stdin.flush()

    video = json.loads(stream.readline())["video"]
    assert video["control"] and not video.get("native") and not video.get("audio")
    frame(0)
    view = json.loads(cli.stdout.readline())["params"]["view"]
    start = time.perf_counter()
    requests = views = reply_bytes = 0
    last = len(frames)-1
    for i in range(1, last+1):
        if mode == "single":
            request(i, "open", revision=view["revision"], anchor=PAGES[i-1],
                    text=PAGES[i], expect={"text": PAGES[i+1]})
            requests += 1
        elif i == 1:
            request(i, "navigate", revision=view["revision"], anchor=PAGES[0],
                    path=PAGES[1:-1] if mode == "batch" else [PAGES[1]], more=mode == "stream")
            requests += 1
        action = json.loads(stream.readline())
        assert action["action"] == "tap" and .10 < action["point"][0] < .48, action
        y = .23 if i % 2 else .37
        assert abs(action["point"][1] - y) < .045, action
        if mode == "stream" and i < last:
            # The next decision arrives before the prior gesture's release.
            request(i+1, "navigate", after=i, path=[PAGES[i+1]], more=i+1 < last)
            requests += 1
        time.sleep(.065)
        emit("video_gesture", swipe=dict(released_at=stamp(), reports=2))
        frame(i)
        if mode == "batch" and i < last:
            continue
        line = cli.stdout.readline()
        reply_bytes += len(line.encode())
        reply = json.loads(line)
        assert reply["id"] == requests - int(mode == "stream" and i < last), reply
        result = reply["result"]
        assert result["verified"] and result["outcome"] == "done", result
        assert result["taps"] == (last if mode == "batch" else 1)
        if mode != "single":
            assert result["completed"] == result["taps"] and result["match"]["text"] == PAGES[i]
        view = result.get("view")
        if view:
            views += 1
    elapsed = (time.perf_counter() - start) * 1000
    assert views == (last if mode == "single" else 1)
    assert view and any(item[0] == PAGES[-1] for item in view["items"])
    request(90, "stop")
    stopped = json.loads(cli.stdout.readline())["result"]
    action = json.loads(stream.readline())["action"]
    assert stopped and action == "stop"
    emit("complete", final=True)
    return dict(milliseconds=round(elapsed, 1), requests=requests, views=views, reply_bytes=reply_bytes)


def main():
    if not __debug__:
        raise RuntimeError("Run with Python assertions enabled to verify each gesture")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--candidate", type=Path, default=ROOT / ".build/lyo-nodus-ios-ota")
    parser.add_argument("--baseline", type=Path, help="Earlier client used for individual open calls")
    parser.add_argument("--trials", type=int, default=3, choices=range(1, 31))
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(dir="/tmp") as tmp:
        frames = menu_frames(Path(tmp))
    samples = {"single": [], "batch": [], "stream": []}
    for i in range(args.trials):
        for mode in (samples if i % 2 == 0 else reversed(samples)):
            binary = args.baseline if mode == "single" and args.baseline else args.candidate
            measurement = trial(binary.resolve(), mode, frames)
            samples[mode].append(measurement)
            print(json.dumps(dict(mode=mode, trial=i+1, **measurement)), flush=True)
    print(json.dumps({mode: {k: statistics.median(row[k] for row in rows) for k in rows[0]}
                      for mode, rows in samples.items()}))


if __name__ == "__main__":
    main()
