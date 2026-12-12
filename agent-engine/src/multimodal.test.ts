import { describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { createAgentPiServer } from "./server.ts";
import { EMPTY_MESSAGE_WITH_IMAGES_PROMPT, resolvePromptText, toPiImages } from "./session.ts";

describe("multimodal image passthrough", () => {
  test("maps request images onto Pi image content and keeps mime type", () => {
    const images = toPiImages([
      { data: " aGVsbG8= ", mime_type: "image/jpeg", name: "a.jpg" },
      { data: "", mime_type: "image/png" },
      { data: "d29ybGQ=", mime_type: "" },
    ]);
    expect(images).toEqual([
      { type: "image", data: "aGVsbG8=", mimeType: "image/jpeg" },
      { type: "image", data: "d29ybGQ=", mimeType: "image/png" },
    ]);
    expect(toPiImages(undefined)).toEqual([]);
    expect(toPiImages([])).toEqual([]);
  });

  test("falls back to default prompt text when only images are attached", () => {
    expect(resolvePromptText({ message: "  看这张图", images: [] })).toBe("看这张图");
    expect(resolvePromptText({ message: "", images: [{ data: "aGk=", mime_type: "image/png" }] })).toBe(
      EMPTY_MESSAGE_WITH_IMAGES_PROMPT,
    );
    expect(resolvePromptText({ message: " ", images: [] })).toBe("");
  });

  test("accepts images-only turns and rejects turns without text or images", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-image-test-"));
    let observed: { message: string; images?: Array<{ data: string; mime_type: string; name?: string }> } | null = null;
    const instance = createAgentPiServer({
      port: 0,
      internalToken: "secret-img",
      sessionsDir: tmp,
      agentDir: join(tmp, ".state"),
      skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
      extensionsDirs: [resolve(dirname(import.meta.dir), "extensions")],
      extensionsEnabled: false,
      defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
      idleExitMs: 0,
      onTurn: async (req, emit) => {
        observed = { message: req.message, images: req.images };
        await emit({ type: "done", reply: "图片已收到", model_key: req.llm.model_key });
      },
    });

    try {
      const baseUrl = `http://127.0.0.1:${instance.server.port}`;
      const basePayload = {
        session_key: "primary:user:1",
        session_id: 1,
        turn_id: 2,
        user_id: 1,
        controller_run_id: 3,
        channel: "web",
        enabled_tools: ["feed_recent"],
        llm: {
          provider: "openai",
          base_url: "https://example.invalid/v1",
          api_key: "k",
          model: "m",
          model_key: "openai/m",
        },
      };

      const imageTurn = await fetch(`${baseUrl}/v1/turns`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Internal-Agent-Token": "secret-img" },
        body: JSON.stringify({
          ...basePayload,
          message: "",
          images: [{ data: "aGVsbG8=", mime_type: "image/png", name: "shot.png" }],
        }),
      });
      expect(imageTurn.status).toBe(200);
      await imageTurn.text();
      expect(observed?.images).toEqual([{ data: "aGVsbG8=", mime_type: "image/png", name: "shot.png" }]);

      const emptyTurn = await fetch(`${baseUrl}/v1/turns`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Internal-Agent-Token": "secret-img" },
        body: JSON.stringify({ ...basePayload, message: "", images: [] }),
      });
      expect(emptyTurn.status).toBe(400);
      expect(await emptyTurn.text()).toContain("missing message or images");
    } finally {
      instance.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });
});
