#!/usr/bin/env python3
"""Make web/tv/fonts/inter-ledger.woff2, the Ledger TV style's font.

From the official Inter release (https://github.com/rsms/inter/releases,
Inter-4.1.zip, sha256 9883fdd4a49d4fb66bd8177ba6625ef9a64aa45899767dde3d36aa425756b11e):

    python3 -I tools/fonts/subset-inter.py <unzipped>/InterVariable.ttf web/tv/fonts/inter-ledger.woff2

Needs fontTools and brotli (pip install fonttools brotli). It keeps the
weight axis from 400 to 700 (Ledger draws at 500, 600 and 700), fixes the
optical size at 14 (text), and keeps Latin (with Latin Extended and
Vietnamese), general punctuation, arrows and the check mark. Characters it
drops fall back to the system font. Inter is under the SIL Open Font
Licence 1.1 (web/tv/fonts/LICENSE-Inter.txt), which allows a subset to be
bundled; Inter has no reserved font name.
"""
import io
import sys

from fontTools import subset
from fontTools.ttLib import TTFont
from fontTools.varLib import instancer

UNICODES = ("U+0020-007E,U+00A0-024F,U+0259,U+02BB-02BC,U+02C6-02DD,U+0300-036F,"
            "U+1E00-1EFF,U+2010-2027,U+2030-203A,U+2044,U+20AC,U+2122,U+2190-2193,"
            "U+2212,U+2713,U+2715")


def main(src, dst):
    buf = io.BytesIO()
    src = TTFont(src, recalcTimestamp=False)  # keeps the release's date: the same output every run
    instancer.instantiateVariableFont(src, {"opsz": 14, "wght": (400, 700)}).save(buf)
    buf.seek(0)
    font = TTFont(buf, recalcTimestamp=False)  # saved and read back: subsetting the instancer's own result fails
    opts = subset.Options()
    opts.flavor = "woff2"
    opts.layout_features = ["kern", "liga", "calt", "tnum", "case", "ccmp", "locl", "mark", "mkmk"]
    opts.name_IDs = [0, 1, 2, 3, 4, 5, 6, 13, 14]  # keeps the copyright and licence entries
    opts.name_languages = [0x409]
    opts.notdef_outline = True
    opts.hinting = False
    s = subset.Subsetter(opts)
    s.populate(unicodes=subset.parse_unicodes(UNICODES))
    s.subset(font)
    font.flavor = "woff2"
    font.save(dst)


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: subset-inter.py InterVariable.ttf out.woff2")
    main(sys.argv[1], sys.argv[2])
