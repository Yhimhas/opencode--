"""Download only the pinned local VLM and projector. No ticket data or credentials."""
import concurrent.futures
import hashlib
from pathlib import Path
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2] / "data" / "vlm"
REPO = "Qwen/Qwen3-VL-4B-Instruct-GGUF"
REV = "1cd86afb9a95c410a6038ab3b40d8b578c892266"
FILES = {
    "Qwen3VL-4B-Instruct-Q4_K_M.gguf": (2497281664, "66358cb18bb6b3b1b6675aa412c7a88ef01d228f481184d13668e5201c730a0a"),
    "mmproj-Qwen3VL-4B-Instruct-Q8_0.gguf": (453974304, "30ba2c7dd3127a4561b6cba9d13d0f711c91bdb38742e2f56d73c8cb596bd06d"),
}


def obtain(name):
    size, digest = FILES[name]
    dest = ROOT / name
    tmp = dest.with_suffix(".gguf.part")
    if not dest.exists():
        for attempt in range(6):
            offset = tmp.stat().st_size if tmp.exists() else 0
            if offset >= size:
                break
            url = (f"https://huggingface.co/{REPO}/resolve/{REV}/{name}" if attempt % 2 == 0
                   else f"https://www.modelscope.cn/models/{REPO}/resolve/master/{name}")
            req = urllib.request.Request(url, headers={"Range": f"bytes={offset}-"} if offset else {})
            try:
                with urllib.request.urlopen(req, timeout=75) as r:
                    if offset and not r.headers.get("Content-Range","").startswith(f"bytes {offset}-"):
                        raise OSError("Cannot resume")
                    with tmp.open("ab") as f:
                        for block in iter(lambda: r.read(1024*1024), b""):
                            f.write(block)
                            if f.tell() % (128*1024*1024) == 0:
                                print(name, f.tell(), flush=True)
            except OSError as exc:
                print(name, type(exc).__name__, "retrying", flush=True)
                time.sleep(2)
    path = dest if dest.exists() else tmp
    with path.open("rb") as f:
        if path.stat().st_size != size or hashlib.file_digest(f, "sha256").hexdigest() != digest:
            raise RuntimeError(f"size or checksum mismatch: {name}")
    if path != dest:
        path.rename(dest)
    print("verified", name, flush=True)


if __name__ == "__main__":
    ROOT.mkdir(parents=True, exist_ok=True)
    with concurrent.futures.ThreadPoolExecutor(2) as pool:
        list(pool.map(obtain, FILES))
