"""Create the local CSIG receipt benchmark. Never extract whole archive members to disk."""
from __future__ import annotations

import argparse
import datetime
import hashlib
import io
import json
from pathlib import Path
import re
import tarfile
import tempfile
import urllib.request
import zipfile
from collections import Counter, defaultdict
from decimal import Decimal

import cv2
import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
STORE = ROOT / "eval/private"
ARCHIVE = STORE / "train.tgz"
REPO = "senioraitest/Chinese-English-Training-Dataset-for-Shopping-Receipt-Information"
URL = f"https://www.modelscope.cn/api/v1/datasets/{REPO}/repo?Revision=master&FilePath=train.tgz"
SHA = "4c6594505898d7efd614a82424326e790c69a9e2f51acbd7c5b83a063ee0ed94"
VERSION = "csig-v1"
LAYOUTS = {"长盛缘": ("A", 6), "天意家": ("B", 6), "弘发": ("C", 4),
           "小绿荳": ("D", 7), "谊品生": ("E", 7)}
# No payment order numbers, transaction timestamps, staff, card data, QR codes or merchandise.
NUMBER = re.compile(r"(?:单号|流水号|小票号):(\d{5,9}|\d{2}X\d{12}|POS\d{18})")
DATE = re.compile(r"(?:日期|交易时间|销售时间|时间|交易日期)?:?(\d{2,4}[-./]\d{1,2}[-./]\d{1,2})")
PAID = re.compile(r"(?:实收人民币|实收|实付款):?([0-9.]+)?")
CONTEXT = re.compile(
    r"(?:销售小票|时间:|交易时间:|品名|商品名称|单价|数量|金额|小计|原价|成交价|"
    r"品名[/／]条码|条码[/／]品名|原价[/／]数量|实价[/／]金额|应付款:|找零金额:|回找:|"
    r"(?:总金额|应收金额|应收|应付|找零|回找|合计):\d{1,4}\.\d{1,2}|"
    r"售出商品数:\d{1,3}件[,，]合计:\d{1,4}\.\d{1,2}|谢谢惠顾[,，！!]?)"
)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encoded(obj):
    return (json.dumps(obj, ensure_ascii=False, sort_keys=True, indent=2) + "\n").encode()


def check_archive():
    with ARCHIVE.open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != SHA:
            raise ValueError("Unexpected CSIG archive checksum")


def members(folder, ext):
    pattern = re.compile(rf"train/{folder}/zh_(\d+)\.{ext}")
    with tarfile.open(ARCHIVE, "r|gz") as tar:
        for entry in tar:
            match = pattern.fullmatch(entry.name)
            if match and entry.isfile():
                yield int(match[1]), tar.extractfile(entry).read()


def norm(s):
    return "".join(s.split()).replace("：", ":")


def identify(gt, rows):
    texts = [norm(r["label"]) for r in rows]
    hits = defaultdict(list)
    if not re.fullmatch(r"\d+\.?\d*", gt["total"]):
        return
    for i, text in enumerate(texts):
        if m := DATE.fullmatch(text):
            y, mm, dd = map(int, re.split("[-./]", m[1]))
            try:
                if datetime.date(y if y >= 100 else y+2000, mm, dd).isoformat() == gt["date"]:
                    hits["date"].append((i, m[1], i))
            except ValueError:
                continue
        if m := NUMBER.fullmatch(text):
            hits["number"].append((i, m[1], i))
        if m := PAID.fullmatch(text):
            j = i if m[1] else i + 1
            if j >= len(texts):
                continue
            raw = m[1] or texts[j]
            if re.fullmatch(r"\d{1,4}\.\d{1,2}", raw) and Decimal(raw) == Decimal(gt["total"]) > 0:
                hits["paid"].append((j, raw, i))
    if len(hits) == 3 and all(len(v) == 1 for v in hits.values()):
        return {key: v[0] for key, v in hits.items()}


def select():
    groups = defaultdict(list)
    ie = {i: json.loads(raw) for i, raw in members("ie_labels", "json")}
    ocr = {i: json.loads(raw) for i, raw in members("ocr_labels", "json")}
    if len(ie) != 1405 or ie.keys() != ocr.keys():
        raise ValueError("Unexpected label sets")
    serials = set()
    stats = Counter()
    for i in sorted(ie, key=lambda k: sha(f"{VERSION}:{k}".encode())):
        group = next((v[0] for name, v in LAYOUTS.items() if ie[i]["company"].startswith(name)), None)
        if not group:
            stats["outside_layouts"] += 1
            continue
        target = identify(ie[i], ocr[i])
        if not target:
            stats["missing_ambiguous_or_mismatch"] += 1
            continue
        serial = target["number"][1]
        if serial in serials:
            stats["duplicate_serial"] += 1
            continue
        serials.add(serial)
        groups[group].append((i, target))
        stats["eligible_" + group] += 1

    chosen = {}
    def take(group, split, kind=None, condition=lambda i, t: True):
        item = next(x for x in groups[group] if condition(*x))
        groups[group].remove(item)
        i, target = item
        chosen[i] = (split, group, kind, ocr[i], target)

    # Reserve the source receipts of all traps before the stratified split.
    for kind in ("obscured", "empty", "displaced"):
        for _ in range(3):
            take("A", "trap", kind, lambda i, t: t["paid"][0] != t["paid"][2] and len(t["paid"][1]) >= 4)
    for _ in range(3):
        take("B", "trap", "repeated", lambda i, t: any(
            norm(r["label"]) == "应收:" + t["paid"][1] for r in ocr[i]))
    for group, count in LAYOUTS.values():
        for _ in range(count):
            for split in ("dev", "blind"):
                take(group, split)
    return chosen, dict(stats)


def polygon(row, w, h):
    return np.clip(np.rint(row["points"]).astype(np.int32), [0, 0], [w-1, h-1]).astype(np.int32)


def value_box(points, text, raw):
    """Project an annotated value suffix along the quadrilateral, independently of the tested model."""
    if not text.endswith(raw):
        raise ValueError("Non-suffix field")
    units = sum(1 if c.isascii() else 2 for c in text)
    start = 1 - len(raw) / units
    tl, tr, br, bl = points.astype(float)
    value = np.array([tl + start * (tr - tl), tr, br, bl + start * (br - bl)])
    return list(cv2.boundingRect(np.rint(value).astype(np.int32)))


def process(data, name, group, kind, rows, target):
    with Image.open(io.BytesIO(data)) as im:
        rgb = np.array(im.convert("RGB"))
    h, w = rgb.shape[:2]
    mask = np.zeros((h, w), dtype=np.uint8)
    selected = {j for i, _, label in target.values() for j in (i, label)}
    texts = [norm(row["label"]) for row in rows]
    for i, text in enumerate(texts):
        if CONTEXT.fullmatch(text):
            selected.add(i)
            if text in {"回找:", "找零金额:", "应付款:"} and i+1 < len(rows):
                if re.fullmatch(r"\d{1,4}(?:\.\d{1,2})?", texts[i+1]):
                    selected.add(i+1)
    for i in selected:
        cv2.fillConvexPoly(mask, polygon(rows[i], w, h), 255)
    # Positive mask. Unannotated pixels never reach PNG output, even in the margins.
    rgb[mask == 0] = 255
    fields = {key: {"raw": raw, "box": value_box(polygon(rows[j], w, h), texts[j], raw)}
              for key, (j, raw, _) in target.items()}
    lines = [rows[i]["label"].strip() for i in sorted(selected)]
    readable = dict.fromkeys(fields, True)
    if kind in {"empty", "obscured", "displaced"}:
        x, y, width, height = fields["paid"]["box"]
        region = rgb[y:y+height, x:x+width]
        if kind == "empty":
            region[:] = 255
        elif kind == "obscured":
            region[:, width//4:3*width//4] = 40
        else:
            # Move the final digit into an empty region, breaking the amount's row.
            delta = max(1, round(width / len(fields["paid"]["raw"])))
            block = region[:, -delta:].copy()
            region[:, -delta:] = 255
            dest = next((y0 for y0 in range(y-2*height, 0, -height)
                         if not mask[y0:y0+height, x:x+width].any()), None)
            if dest is None:
                raise ValueError("Cannot displace digit safely")
            rgb[dest:dest+height, x+width-delta:x+width] = block
        fields["paid"] = None
        readable["paid"] = False
        # Do not score an ambiguous partial transcription as full-page truth.
        lines = []
    photo = io.BytesIO()
    Image.fromarray(rgb).save(photo, format="PNG")
    png = photo.getvalue()
    if len(png) > 5 * 1024 * 1024:
        raise ValueError("Image too large")
    case = dict(id=name, image=f"{name}.png", layout=group, fields=fields,
                readable=readable, must_review=kind in {"empty", "obscured", "displaced"},
                trap=kind, lines=lines, width=w, height=h, sha256=sha(png),
                source_sha256=sha(data), serial_sha256=sha(target["number"][1].encode()),
                review="source_ocr_and_ie_crosscheck", box_method="source_quad_suffix")
    return case, png


def bundle(files):
    stream = io.BytesIO()
    with zipfile.ZipFile(stream, "w") as z:
        for name, data in sorted(files.items()):
            z.writestr(zipfile.ZipInfo(name), data)
    return stream.getvalue()


def validate_sample(case, png):
    with Image.open(io.BytesIO(png)) as im:
        if im.info or im.size != (case["width"], case["height"]):
            raise ValueError("Unexpected metadata or geometry")
    for key, field in case["fields"].items():
        if not field:
            if key != "paid" or not case["must_review"]:
                raise ValueError("Missing expected truth")
            continue
        x, y, w, h = field["box"]
        if min(x, y) < 0 or min(w, h) <= 0 or x+w > case["width"] or y+h > case["height"]:
            raise ValueError("Out-of-bounds annotation")


def build(destination, verify):
    chosen, stats = select()
    cases = defaultdict(list)
    outputs = defaultdict(dict)
    for i, data in members("images", "jpg"):
        if i not in chosen:
            continue
        split, group, trap, rows, target = chosen[i]
        name = f"{split}-{group}-{len(cases[split])+1:02d}"
        case, png = process(data, name, group, trap, rows, target)
        validate_sample(case, png)
        cases[split].append(case)
        outputs[split][case["image"]] = png
    all_cases = [c for batch in cases.values() for c in batch]
    for key in ("source_sha256", "serial_sha256", "sha256"):
        if len({c[key] for c in all_cases}) != 72:
            raise ValueError("Missing or repeated source / serial / image")
    for split, count in {"dev": 30, "blind": 30, "trap": 12}.items():
        if len(cases[split]) != count:
            raise ValueError("Incorrect split")
        outputs[split]["cases.json"] = encoded(cases[split])
    sealed = bundle(outputs.pop("blind"))
    index = dict(version=VERSION, dataset=REPO, archive_sha256=SHA, selection=stats,
                 blind_zip_sha256=sha(sealed), manifest_sha256={k: sha(encoded(v)) for k, v in cases.items()},
                 splits={k: dict(Counter(c["layout"] for c in v)) for k, v in cases.items()},
                 traps=dict(Counter(c["trap"] for c in cases["trap"])))
    if index != json.loads((ROOT / "eval/week1/freeze.json").read_bytes()):
        raise ValueError("Regenerated split does not match the pinned version")
    if verify:
        for split, files in outputs.items():
            for filename, expected in files.items():
                if (destination / split / filename).read_bytes() != expected:
                    raise ValueError(f"Changed file in {split}")
        if sha((destination / "blind.zip").read_bytes()) != index["blind_zip_sha256"]:
            raise ValueError("Broken blind seal")
        if json.loads((destination / "index.json").read_bytes()) != index:
            raise ValueError("Local index differs from frozen index")
        print("Verified: 72 independent receipts, geometry, metadata, source rebuild and sealed ZIP digest.")
        return
    destination.mkdir(parents=True)
    for split, files in outputs.items():
        folder = destination / split
        folder.mkdir()
        for name, data in files.items():
            (folder / name).write_bytes(data)
    (destination / "blind.zip").write_bytes(sealed)
    (destination / "index.json").write_bytes(encoded(index))
    print(encoded(index).decode())


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--download", action="store_true", help="Fetch the pinned public archive if absent")
    parser.add_argument("--verify-source", action="store_true", help="Compare a fresh in-memory build, without writing")
    parser.add_argument("--out", type=Path, default=STORE / VERSION)
    args = parser.parse_args()
    if not args.verify_source and args.out.exists():
        raise FileExistsError(f"Refuse to overwrite existing freeze: {args.out}")
    if args.download and not ARCHIVE.exists():
        STORE.mkdir(parents=True, exist_ok=True)
        # Only a download created here is temporary. Never remove a supplied archive.
        with tempfile.NamedTemporaryFile(dir=STORE, suffix=".tgz", delete_on_close=False) as file:
            ARCHIVE = Path(file.name)
            with urllib.request.urlopen(URL, timeout=120) as response:
                for chunk in iter(lambda: response.read(1024 * 1024), b""):
                    file.write(chunk)
            file.close()
            check_archive()
            build(args.out, args.verify_source)
    else:
        check_archive()
        build(args.out, args.verify_source)
