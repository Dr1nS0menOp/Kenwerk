"""Throwaway proof of wave OF0: print the text of every saved copy in out/saves."""
import glob
import re
import sys
import zipfile

PARTS = {"docx": ["word/document.xml"], "xlsx": ["xl/sharedStrings.xml", "xl/worksheets/sheet1.xml"], "pptx": None}


def text_of(path):
    ext = path.rsplit(".", 1)[-1]
    with zipfile.ZipFile(path) as z:
        names = z.namelist()
        if ext == "pptx":
            parts = sorted(n for n in names if re.match(r"ppt/slides/slide\d+\.xml$", n))
        else:
            parts = [n for n in PARTS.get(ext, []) if n in names]
        out = []
        for part in parts:
            xml = z.read(part).decode("utf-8", "replace")
            out.append(" ".join(re.findall(r"<(?:w:t|a:t|t|v)[^>]*>([^<]*)<", xml)))
        return " | ".join(out)


def main():
    root = sys.argv[1] if len(sys.argv) > 1 else "/srv/work/kenwerk-wave-of0/out/saves"
    for path in sorted(glob.glob(root + "/*")):
        try:
            print(path.rsplit("/", 1)[-1], "->", text_of(path)[:300])
        except (zipfile.BadZipFile, KeyError) as err:
            print(path, "unreadable:", err)


if __name__ == "__main__":
    main()
