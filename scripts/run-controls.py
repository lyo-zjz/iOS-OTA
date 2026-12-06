"""Run identifier-based controls in an installed, signed iOS OTA XCTest bundle."""
import argparse
import json
from pathlib import Path
import plistlib
import subprocess
import tempfile


def verify_receipt(output, actions):
    result = json.loads((output / "result.json").read_bytes())
    passes = [case for suite in result["suites"] for case in suite["TestCases"] or []
              if case["ClassName"].split(".")[-1] == "IOSOTAControls"
              and case["MethodName"].removesuffix("()") == "testPerformActions" and case["Status"] == "passed"]
    if not result["ok"] or result["passed"] != 1 or len(passes) != 1:
        raise SystemExit("Missing successful IOSOTAControls receipt")
    trees = {item["Name"]: Path(item["Path"]) for item in passes[0]["Attachments"] or []
             if item["UniformTypeIdentifier"] == "public.json"}
    for index, step in enumerate(actions, start=1):
        if step["action"] == "inspect":
            name = f"controls-{index}.json"
            tree = trees.get(name)
            if tree is None or tree.resolve().parent != (output / "attachments").resolve():
                raise SystemExit(f"Missing tree for step {index}")
            snapshot = json.loads(tree.read_bytes())
            if not isinstance(snapshot.get("children"), list) or "frame" not in snapshot:
                raise SystemExit(f"Invalid tree for step {index}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--profile", required=True, type=Path)
    parser.add_argument("--app-id", required=True)
    parser.add_argument("--runner-id", default="dev.lyo.ios-ota-controls.xctrunner")
    parser.add_argument("--test-bundle", default="IOSOTAControls.xctest")
    parser.add_argument("--actions", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--ota", default="lyo-nodus-ios-ota", help="installed iOS OTA executable")
    args = parser.parse_args()
    actions = json.loads(args.actions.read_bytes())
    if not isinstance(actions, list) or not actions:
        parser.error("actions must be a nonempty JSON array")
    selector = "IOSOTAControls/testPerformActions"
    plan = {
        "__xctestrun_metadata__": {"FormatVersion": 1},
        "IOSOTAControls": {
            "IsUITestBundle": True, "TestHostBundleIdentifier": args.runner_id,
            "TestBundlePath": args.test_bundle, "OnlyTestIdentifiers": [selector],
            "EnvironmentVariables": {"IOS_OTA_UI_APP": args.app_id, "IOS_OTA_UI_ACTIONS": json.dumps(actions)},
        },
    }
    with tempfile.NamedTemporaryFile(suffix=".xctestrun") as handle:
        plistlib.dump(plan, handle)
        handle.flush()
        completed = subprocess.run([args.ota, "run-tests", "--profile", args.profile,
                                    "--xctestrun", handle.name, "--output", args.output])
    if completed.returncode:
        return completed.returncode
    verify_receipt(args.output, actions)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
