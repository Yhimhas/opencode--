import { createServer } from "node:http";

const engine = process.env.OCR_ENGINE ?? "rapidocr";
if (!["rapidocr", "fixture"].includes(engine)) throw Error("Invalid OCR_ENGINE");
const reader = engine === "rapidocr" ? await import("./rapidocr.ts") : await import("./fixture.ts");
const limit = 5 * 1024 * 1024;
let busy = false;

const server = createServer({ requestTimeout: 15_000 }, async (req, res) => {
  const send = (status: number, payload: object) => {
    res.writeHead(status, { "Content-Type": "application/json; charset=utf-8", "Cache-Control": "no-store" });
    res.end(JSON.stringify(payload));
  };
  if (req.method === "GET" && req.url === "/healthz") {
    return send(200, { ok: true, engine, version: reader.version });
  }
  if (req.method !== "POST" || req.url !== "/extract") return send(404, { error: "not_found" });
  if (Number(req.headers["content-length"]) > limit) return send(413, { error: "too_large" });
  // A single local model handles one frame at a time. Never interleave worker replies.
  if (busy) return send(503, { error: "busy" });
  busy = true;
  try {
    const chunks: Buffer[] = [];
    let size = 0;
    for await (const chunk of req) {
      size += chunk.length;
      if (size > limit) return send(413, { error: "too_large" });
      chunks.push(chunk);
    }
    if (!size) return send(400, { error: "empty_image" });
    const result = await reader.extract(Buffer.concat(chunks, size));
    if (result.error === "invalid_image") return send(422, result);
    if (result.error === "inference_failed") return send(502, result);
    send(200, result);
  } catch {
    send(500, { error: "ocr_failed" });
  } finally {
    busy = false;
  }
});

server.listen(3000, process.env.OCR_BIND ?? "127.0.0.1", () => {
  console.log("OCR listening on port 3000", reader.version);
});
