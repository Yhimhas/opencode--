"""One offline RapidOCR instance. Input: 4-byte big-endian length + image. Output: JSON lines."""

import hashlib
import json
import sys
from importlib.metadata import version
from io import BytesIO
from pathlib import Path

import cv2
import numpy as np
import rapidocr
from PIL import Image

MODEL_FILES = {
    "Det": ("PP-OCRv6_det_small.onnx", "090f04abcd9d9a7498bc4ebf677e4cb9bdce1fe4197ddb7e529f1ef44e1ff94f"),
    "Cls": ("ch_ppocr_mobile_v2.0_cls_mobile.onnx", "e47acedf663230f8863ff1ab0e64dd2d82b838fceb5957146dab185a89d6215c"),
    "Rec": ("PP-OCRv6_rec_small.onnx", "6f327246b50388f3c176ae304bd95767ea6dc0c9ae92153ef8cbe210b3c14884"),
}
ENGINE = f"rapidocr-{version('rapidocr')}/ppocr-v6-small/ort-{version('onnxruntime')}"


def load_engine():
    params = {
        "Global.log_level": "error",
        "Global.return_word_box": True,
        "Global.return_single_char_box": True,
        "EngineConfig.onnxruntime.intra_op_num_threads": 3,
        "EngineConfig.onnxruntime.inter_op_num_threads": 1,
    }
    # Use only weights shipped in the pinned wheel. No first-request downloads.
    root = Path(rapidocr.__file__).parent / "models"
    for task, (name, digest) in MODEL_FILES.items():
        model = root / name
        if hashlib.sha256(model.read_bytes()).hexdigest() != digest:
            raise RuntimeError(f"Unexpected {task} weights")
        params[f"{task}.model_path"] = str(model)
    engine = rapidocr.RapidOCR(params=params)
    # Exercise lazy model loading before the HTTP health check can report ready.
    probe = np.full((100, 300, 3), 255, np.uint8)
    cv2.putText(probe, "12345", (25, 68), cv2.FONT_HERSHEY_SIMPLEX, 2, (0, 0, 0), 3)
    if not engine(probe).txts:
        raise RuntimeError("OCR warm-up failed")
    return engine


def decode(data):
    # Use the stored pixels, not the EXIF display orientation. Go uses the same frame.
    with Image.open(BytesIO(data), formats=["PNG", "JPEG"]) as img:
        w, h = img.size
        if w * h > 12_000_000 or min(w, h) < 16 or max(w, h) > 8 * min(w, h):
            raise ValueError("image dimensions outside supported range")
        if getattr(img, "n_frames", 1) != 1:
            raise ValueError("expected one still image")
        if "A" in img.getbands() or "transparency" in img.info:
            rgba = img.convert("RGBA")
            img = Image.new("RGB", img.size, "white")
            img.paste(rgba, mask=rgba.getchannel("A"))
        return cv2.cvtColor(np.asarray(img.convert("RGB")), cv2.COLOR_RGB2BGR)


def ink_box(gray, x, y, right, bottom):
    """Trim blank margins on dark-on-light receipts without changing the raw detection."""
    crop = gray[y:bottom, x:right]
    if int(crop.max()) - int(crop.min()) < 35:
        return None
    _, mask = cv2.threshold(crop, 0, 255, cv2.THRESH_BINARY_INV | cv2.THRESH_OTSU)
    fraction = cv2.countNonZero(mask) / mask.size
    if not 0.02 <= fraction <= 0.5:
        return None
    dx, dy, width, height = cv2.boundingRect(mask)
    # If thresholding isolated just a small fragment, keep the detector box.
    if width < crop.shape[1] * 0.6 or height < crop.shape[0] * 0.35:
        return None
    return [max(x, x + dx - 1), max(y, y + dy - 1),
            min(right, x + dx + width + 1), min(bottom, y + dy + height + 1)]


def recognize(engine, img):
    output = engine(img)
    if not output.txts:
        return []
    height, width = img.shape[:2]
    gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY)
    lines = []
    for i, (text, points, score) in enumerate(zip(output.txts, output.boxes, output.scores, strict=True)):
        quad = np.clip(np.rint(points).astype(int), 0, [width, height])
        x, y = quad.min(axis=0).tolist()
        right, bottom = quad.max(axis=0).tolist()
        if not text.strip() or right <= x or bottom <= y:
            continue
        line = {
            "text": text,
            "confidence": float(score) if score is not None else None,
            "quad": quad.tolist(),
            "box": [x, y, right - x, bottom - y],
            "ink": ink_box(gray, x, y, right, bottom),
        }
        # Character positions are used only to split a combined label/value line.
        # Ignore incomplete alignments rather than inventing a position by text length.
        words = output.word_results[i] if i < len(output.word_results) else None
        if words and all(len(c) == 1 and box is not None for c, _, box in words):
            if "".join(c for c, _, _ in words) == text:
                glyphs = np.clip(np.array([box for _, _, box in words], dtype=int), [x, y], [right, bottom])
                line["glyphs"] = np.hstack((glyphs.min(axis=1), glyphs.max(axis=1))).tolist()
        lines.append(line)
    return lines


def send(payload):
    print(json.dumps(payload, ensure_ascii=True, allow_nan=False, separators=(",", ":")), flush=True)


def main():
    engine = load_engine()
    send({"ready": ENGINE})
    stream = sys.stdin.buffer
    while header := stream.read(4):
        size = int.from_bytes(header, "big")
        if len(header) != 4 or not 0 < size <= 5 * 1024 * 1024:
            return
        data = stream.read(size)
        if len(data) != size:
            return
        try:
            image = decode(data)
        except (OSError, ValueError, SyntaxError, Image.DecompressionBombError):
            send({"error": "invalid_image"})
            continue
        try:
            send({"lines": recognize(engine, image)})
        except Exception:
            # Keep raw input and OCR text out of logs and error responses.
            send({"error": "inference_failed"})
        finally:
            del data, image


if __name__ == "__main__":
    main()
