import { spawn } from "node:child_process";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { mapReceipt } from "./fields.ts";

const python = join(import.meta.dirname, ".venv", process.platform === "win32" ? "Scripts/python.exe" : "bin/python");
const child = spawn(python, ["-I", "-u", join(import.meta.dirname, "worker.py")], {
  windowsHide: true, stdio: ["pipe", "pipe", "inherit"],
});
const replies = createInterface({ input: child.stdout, crlfDelay: Infinity })[Symbol.asyncIterator]();

function unavailable() {
  console.error("RapidOCR worker unavailable. Check services/ocr/.venv and the pinned models.");
  process.exit(1);
}
child.on("error", unavailable);
child.stdin.on("error", unavailable);
child.on("exit", unavailable);
process.on("exit", () => child.kill());

async function receive(timeoutMs: number) {
  // A timed-out stream must not be reused for another image.
  const timeout = setTimeout(() => child.kill(), timeoutMs);
  try {
    const reply = await replies.next();
    if (reply.done) unavailable();
    return JSON.parse(reply.value);
  } finally {
    clearTimeout(timeout);
  }
}

const ready = await receive(60_000);
if (!ready.ready?.startsWith("rapidocr-")) unavailable();
export const version = ready.ready + "/receipt-v3";

export async function extract(data: Buffer) {
  const header = Buffer.alloc(4);
  header.writeUInt32BE(data.length);
  child.stdin.write(header);
  child.stdin.write(data);
  const reply = await receive(13_000);
  if (reply.error) return { version, error: reply.error };
  return { version, ...mapReceipt(reply.lines) };
}
