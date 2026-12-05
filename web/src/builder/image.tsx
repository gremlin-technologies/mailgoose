// Choosing an image for an image block, shared by the email designer and the
// form builder (MG-151): upload a new one, or pick one uploaded before.
import { useCallback, useState } from "react";

import { useApi } from "../api/context";
import { attempt, type Failure } from "../api/result";
import type { components } from "../api/schema";
import { useLoad } from "../components";

type Image = components["schemas"]["Image"];

/** The largest picture the upload API takes. */
export const maxImageBytes = 5 * 1024 * 1024;

/** Uploads an image, or picks one uploaded before. */
export function ImagePicker({ src, choose }: { src: string; choose: (src: string) => void }) {
  const api = useApi();
  const [failure, setFailure] = useState<Failure>();
  const [uploading, setUploading] = useState(false);
  const [browsing, setBrowsing] = useState(false);

  async function upload(file?: File) {
    setFailure(undefined);
    if (!file) return;
    if (file.size > maxImageBytes) {
      setFailure({ code: "invalid_image", message: "The image is over 5 MB.", hint: "Resize or compress it, then try again.", status: 0 });
      return;
    }
    setUploading(true);
    const res = await attempt(async () => api.POST("/v1/images", { body: { data: await base64(file), file_name: file.name } }));
    setUploading(false);
    if (!res.ok) return setFailure(res.failure);
    if (res.data) choose(res.data.url);
  }

  return (
    <div className="stack image-picker">
      {src && <img className="image-current" src={src} alt="The image now" />}
      <label className="field">
        <span>{uploading ? "Uploading…" : "Upload a new picture (JPEG, PNG, GIF or WebP, up to 5 MB)"}</span>
        <input
          type="file"
          accept="image/jpeg,image/png,image/gif,image/webp"
          disabled={uploading}
          onChange={(e) => {
            void upload(e.target.files?.[0]);
            e.target.value = "";
          }}
        />
      </label>
      {failure && (
        <p className="field-error" role="alert">
          {failure.message} {failure.hint}
        </p>
      )}
      {browsing ? (
        <ImageLibrary
          choose={(url) => {
            choose(url);
            setBrowsing(false);
          }}
          close={() => setBrowsing(false)}
        />
      ) : (
        <div>
          <button type="button" className="button small" onClick={() => setBrowsing(true)}>
            Choose from your images
          </button>
        </div>
      )}
    </div>
  );
}

function ImageLibrary({ choose, close }: { choose: (url: string) => void; close: () => void }) {
  const api = useApi();
  const [cursor, setCursor] = useState<string>();
  const load = useCallback(
    () => attempt(() => api.GET("/v1/images", { params: { query: { limit: 24, ...(cursor ? { cursor } : {}) } } })),
    [api, cursor],
  );
  const { state, reload } = useLoad(load);
  return (
    <div className="panel stack" role="group" aria-label="Your images">
      {state.status === "loading" && <p className="muted small">Loading your images…</p>}
      {state.status === "failed" && (
        <p className="field-error">
          {state.failure.message}{" "}
          <button type="button" className="link" onClick={reload}>
            Try again
          </button>
        </p>
      )}
      {state.status === "ok" && state.data.data.length === 0 && <p className="muted small">No images yet. Upload one above.</p>}
      {state.status === "ok" && (
        <ul className="image-grid plain">
          {state.data.data.map((img: Image) => (
            <li key={img.id}>
              <button type="button" className="image-choice" aria-label={`Use ${img.file_name}`} onClick={() => choose(img.url)}>
                <img src={img.url} alt="" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="row">
        {state.status === "ok" && state.data.next_cursor && (
          <button type="button" className="button small" onClick={() => setCursor(state.data.next_cursor ?? undefined)}>
            More
          </button>
        )}
        <button type="button" className="button small" onClick={close}>
          Close
        </button>
      </div>
    </div>
  );
}

/** A file's bytes in standard base64, as the upload API takes them. */
export async function base64(file: File): Promise<string> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
}
