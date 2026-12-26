#!/usr/bin/env python3
"""One-shot on-demand bridge to ok-use tools (no resident MCP server).

Usage:
  ok_use_call.py help
  ok_use_call.py <tool> '<json args>'
"""
import json
import sys

PY_EXE = r"C:\Users\38065\AppData\Roaming\uv\tools\ok-use\Scripts\python.exe"


def main() -> int:
    try:
        sys.stdout.reconfigure(encoding="utf-8")
        sys.stderr.reconfigure(encoding="utf-8")
    except Exception:
        pass
    argv = sys.argv[1:]
    from ok_use.client import connect

    if not argv or argv[0] in ("help", "-h", "--help", "list"):
        ok = connect(local=None, timeout=60)
        print("\n".join(ok.tools()))
        return 0
    tool = argv[0]
    raw = argv[1] if len(argv) > 1 else "{}"
    try:
        args = json.loads(raw)
        if not isinstance(args, dict):
            raise ValueError("arguments must be a JSON object")
    except Exception as error:
        print(json.dumps({"error": f"invalid JSON args: {error}"}, ensure_ascii=False))
        return 2
    try:
        ok = connect(local=None, timeout=120)
        result = ok.call(tool, **args)
        if isinstance(result, dict) and isinstance(result.get("image"), (bytes, bytearray)):
            result = {k: v for k, v in result.items() if k != "image"}
            result["image_bytes"] = "suppressed; pass path to save a screenshot"
        print(json.dumps(result, ensure_ascii=False, default=str))
        return 0
    except Exception as error:
        print(json.dumps({"error": str(error)}, ensure_ascii=False))
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
