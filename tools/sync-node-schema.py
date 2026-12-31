"""Regenerate the embedded DDoS parameter-schema JSON in node_ddos_agent.py.

Usage (from repository root):
    python tools/sync-node-schema.py
"""
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
AGENT = ROOT / "cmd" / "raincough" / "node_ddos_agent.py"
START = "# BEGIN GENERATED METHOD SCHEMAS"
END = "# END GENERATED METHOD SCHEMAS"


def main():
    raw = subprocess.check_output(["go", "run", "./cmd/ddos-schema-dump"], cwd=ROOT)
    specs = json.loads(raw)
    schemas = {s["id"]: s.get("params_schema") or {} for s in specs}
    blob = json.dumps(schemas, ensure_ascii=False, separators=(",", ":"), sort_keys=True)
    if "'''" in blob:
        raise SystemExit("schema contains triple single quote; cannot embed")
    block = (
        START + "\n"
        "_METHOD_PARAM_SCHEMAS_JSON = r'''" + blob + "'''\n"
        "_METHOD_PARAM_SCHEMAS = json.loads(_METHOD_PARAM_SCHEMAS_JSON)\n"
        + END
    )
    text = AGENT.read_text(encoding="utf-8")
    pattern = re.compile(re.escape(START) + r".*?" + re.escape(END), re.S)
    if pattern.search(text):
        text = pattern.sub(lambda _: block, text, count=1)
    else:
        marker = "METHODS = [r[0] for r in _SPEC_ROWS]"
        if marker not in text:
            raise SystemExit("insertion marker not found in node_ddos_agent.py")
        text = text.replace(marker, block + "\n" + marker, 1)
    AGENT.write_text(text, encoding="utf-8", newline="\n")
    print("embedded schemas:", len(schemas), "bytes:", len(blob))


if __name__ == "__main__":
    main()
