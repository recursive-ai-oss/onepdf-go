#!/usr/bin/env python3
"""Reads Adobe's Core 14 AFM files and writes the widths table gen.py takes as --core14.

Usage: afm2json.py <directory of the unpacked AFM files> > core14-widths.json

The JSON maps each face (the AFM FontName) to {"names": glyph name -> width, "codes": built-in code -> width}.
"""
import glob, json, os, re, sys

out = {}
for path in sorted(glob.glob(os.path.join(sys.argv[1], "*.afm"))):
    face, names, codes = None, {}, {}
    for line in open(path, encoding="latin-1"):
        if line.startswith("FontName "):
            face = line.split()[1]
        m = re.match(r"C\s+(-?\d+)\s*;\s*WX\s+(\d+)\s*;\s*N\s+(\S+)", line)
        if m:
            code, wx, name = int(m.group(1)), int(m.group(2)), m.group(3)
            names[name] = wx
            if code >= 0:
                codes[str(code)] = wx
    out[face] = {"names": names, "codes": codes}
json.dump(out, sys.stdout, sort_keys=True)
