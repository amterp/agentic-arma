#!/usr/bin/env python3
"""Writes the .tar.bz2 fixtures the fetch tests unpack. Go's standard library
reads bzip2 but cannot write it, so the fixtures are made here and committed.
Run from this directory: python3 make-fixtures.py"""
import io
import tarfile


def archive(name, entries):
    with tarfile.open(name, "w:bz2", format=tarfile.GNU_FORMAT) as tar:
        for entry in entries:
            info = tarfile.TarInfo(entry["name"])
            info.mtime = 0
            kind = entry.get("type", "file")
            if kind == "dir":
                info.type = tarfile.DIRTYPE
                info.mode = 0o755
                tar.addfile(info)
            elif kind == "symlink":
                info.type = tarfile.SYMTYPE
                info.linkname = entry["target"]
                tar.addfile(info)
            else:
                data = entry.get("data", b"x")
                info.size = len(data)
                info.mode = entry.get("mode", 0o644)
                tar.addfile(info, io.BytesIO(data))


engine = [
    {"name": "engine-1", "type": "dir"},
    {"name": "engine-1/bin", "type": "dir"},
    {"name": "engine-1/bin/tts", "data": b"#!engine\n", "mode": 0o755},
    {"name": "engine-1/espeak-ng-data", "type": "dir"},
    {"name": "engine-1/espeak-ng-data/en_dict", "data": b"gpl data\n"},
    {"name": "engine-1/model.onnx", "data": b"model\n"},
]
archive("good.tar.bz2", engine)
archive("link.tar.bz2", engine + [{"name": "engine-1/evil", "type": "symlink", "target": "/etc/passwd"}])
archive("traversal.tar.bz2", engine + [{"name": "engine-1/../escape", "data": b"out\n"}])
archive("two-top.tar.bz2", engine + [{"name": "other/x", "data": b"x\n"}])
archive("big.tar.bz2", [{"name": "engine-1/model.onnx", "data": b"m" * 2048}])
