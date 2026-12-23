#!/usr/bin/env python3
"""Turn a capture of the test VM into the --demo data set.

Usage: anonymize.py CAPTURE_DIR OUTPUT_DIR   (both holding root/ and user/)
"""
import json
import pathlib
import re
import sys

LOOPS = {f"loop{i}": f"sd{c}" for i, c in enumerate("bcdefghi")}
DISKS = {
    "sda": ("Demo Virtual System Disk", "sata"),
    "sdb": ("Demo SSD 40GB", "sata"),
    "sdc": ("Demo HDD 8GB", "sata"),
    "sdd": ("Demo HDD 8GB", "sata"),
    "sde": ("Demo HDD 10GB", "sas"),
    "sdf": ("Demo HDD 10GB", "sas"),
    "sdg": ("Demo HDD 10GB", "sas"),
    "sdh": ("Demo SSD 6GB", "usb"),
    "sdi": ("Demo Backup 4GB", "usb"),
}
MOUNTS = {
    "/mnt/lab/boot": "/srv/recovery",
    "/mnt/lab/root": "/srv/apps",
    "/mnt/lab/logs": "/var/log/app",
    "/mnt/lab/secure": "/srv/secure",
    "/mnt/lab/media": "/srv/media",
    "/mnt/lab/db": "/var/lib/db",
    "/mnt/lab/vm1": "/var/lib/vm1",
}
SKIP = {"vdb", "fd0", "sr0"}


def rename(text):
    text = re.sub(r"\bloop([0-7])p(\d+)\b", lambda m: LOOPS["loop" + m[1]] + m[2], text)
    text = re.sub(r"\bloop([0-7])\b", lambda m: LOOPS["loop" + m[1]], text)
    text = re.sub(r"\bvda(\d*)\b", r"sda\1", text)
    for old, new in MOUNTS.items():
        text = text.replace(old, new)
    return text


def fix_device(d):
    if d["name"] in DISKS:
        model, tran = DISKS[d["name"]]
        d.update(type="disk", model=model, tran=tran, serial="DEMO-" + d["name"].upper(),
                 rota="HDD" in model, rm=tran == "usb")
    if d.get("children"):
        d["children"] = [fix_device(c) for c in d["children"]]
    return d


def smart(name):
    return json.dumps({"smart_status": {"passed": name != "sdi"},
                       "temperature": {"current": 31 + len(name) + ord(name[-1]) % 7},
                       "power_on_time": {"hours": 4000 + 911 * (ord(name[-1]) - ord("a"))}})


def main(source, target):
    for who in ("root", "user"):
        src, dst = pathlib.Path(source, who), pathlib.Path(target, who)
        for path in sorted(src.rglob("*")):
            rel = path.relative_to(src)
            if not path.is_file() or "smartctl" in path.name or SKIP & set(rel.parts):
                continue
            text = rename(path.read_text())
            if path.name == "lsblk.out":
                doc = json.loads(text)
                doc["blockdevices"] = [fix_device(d) for d in doc["blockdevices"] if d["name"] not in SKIP]
                text = json.dumps(doc, indent=1) + "\n"
            out = dst / rename(str(rel))
            out.parent.mkdir(parents=True, exist_ok=True)
            out.write_text(text)
    for name in DISKS:
        pathlib.Path(target, "root", "cmd", f"smartctl-{name}.out").write_text(smart(name) + "\n")


if __name__ == "__main__":
    main(*sys.argv[1:3])
