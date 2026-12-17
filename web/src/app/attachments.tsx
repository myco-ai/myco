import { useEffect, useRef, useState } from "react";
import { knownSize, noteSize } from "@/app/imageSizes";
import { retryImage } from "@/app/Markdown";
import { Check, Download, Eye, FileText, Loader2 } from "lucide-react";
import { appApi } from "@/appapi";
import type { Attachment } from "@/api";
import { bytes } from "@/app/attach";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { FilePreview, isText, useVersion, type Version } from "@/app/preview";
import { Lightbox } from "@/app/lightbox";

/*
 * The files a message carries, as chat apps show them: pictures as
 * thumbnails (one larger, several in a grid) that open full size; a text
 * file (Markdown, a log, code) as a row that opens to read in the App
 * (preview.tsx); other files as a row you click to save to Downloads
 * (shown in Finder / Explorer). A picture that cannot be read (an older workspace, an expired
 * file) falls back to the row.
 */

const PICTURE = /^image\/(png|jpeg|gif|webp|avif|bmp)$/;
const PICTURE_EXT = /\.(png|jpe?g|gif|webp|avif|bmp)$/i;

export function isPicture(a: Attachment): boolean {
  return a.content_type ? PICTURE.test(a.content_type.split(";")[0].trim()) : PICTURE_EXT.test(a.name);
}

// A video the system web view plays itself (WebKit on macOS, WebView2 on
// Windows): no player library, the page's own <video>.
const VIDEO = /^video\/(mp4|webm|quicktime)$/;
const VIDEO_EXT = /\.(mp4|m4v|webm|mov)$/i;

export function isVideo(a: Attachment): boolean {
  const t = (a.content_type || "").split(";")[0].trim();
  return VIDEO.test(t) || ((!t || t === "application/octet-stream") && VIDEO_EXT.test(a.name));
}

export function MessageAttachments({ hubId, items }: { hubId: string; items: Attachment[] }) {
  // Pictures and videos that would not load (an older workspace, a codec
  // the system cannot play): shown as rows instead.
  const [broken, setBroken] = useState<Set<string>>(new Set());
  const [open, setOpen] = useState<number | null>(null);
  const pictures = items.filter((a) => isPicture(a) && !broken.has(a.file_id));
  const videos = items.filter((a) => !isPicture(a) && isVideo(a) && !broken.has(a.file_id));
  const files = items.filter((a) => broken.has(a.file_id) || (!isPicture(a) && !isVideo(a)));
  const fail = (id: string) => setBroken((b) => new Set(b).add(id));
  return (
    <>
      {videos.length > 0 && (
        <div className="conv-videos">
          {videos.map((a) => <VideoAttachment key={a.file_id} hubId={hubId} a={a} onFail={() => fail(a.file_id)} />)}
        </div>
      )}
      {pictures.length > 0 && (
        <div className={cn("conv-shots", pictures.length === 1 && "is-one")}>
          {pictures.map((a, i) => (
            (() => {
              // The room it took last time, kept while it loads again
              // (imageSizes): the chat does not move under you.
              const key = `${a.file_id}\u0000${pictures.length === 1 ? 1 : 0}`;
              const box = knownSize(key);
              return (
                <button key={a.file_id} type="button" className="conv-attach is-image" onClick={() => setOpen(i)}
                  title={L(E`${a.name} · 点一下看大图`, E`${a.name} · click to enlarge`)}
                  style={box ? { width: box[0], aspectRatio: `${box[0]} / ${box[1]}` } : undefined}>
                  <img src={appApi.attachmentUrl(hubId, a.file_id)} alt={a.name} loading="lazy" draggable={false} data-file={a.file_id}
                    onLoad={(e) => { const r = e.currentTarget.getBoundingClientRect(); noteSize(key, Math.round(r.width), Math.round(r.height)); }}
                    onError={(e) => { if (!retryImage(e.currentTarget)) fail(a.file_id); }} />
                </button>
              );
            })()
          ))}
        </div>
      )}
      {files.length > 0 && (
        <div className="conv-attach-list">
          {files.map((a) => <FileRow key={a.file_id} hubId={hubId} a={a} />)}
        </div>
      )}
      {open !== null && pictures[open] && (
        <Lightbox items={pictures.map((a) => ({ name: a.name, src: appApi.attachmentUrl(hubId, a.file_id), save: () => appApi.saveAttachment(hubId, a.file_id) }))}
          index={open} onIndex={setOpen} onClose={() => setOpen(null)} />
      )}
    </>
  );
}

/** A file that is not a picture: a text file (Markdown, a log, code)
 *  opens to read in the App; anything else saves to Downloads. A file sent
 *  again under the same name says which version it is. */
export function FileRow({ hubId, a }: { hubId: string; a: Attachment }) {
  const version = useVersion(a.file_id);
  const [reading, setReading] = useState(false);
  if (isText(a)) {
    return (
      <>
        <button type="button" className="conv-attach" onClick={() => setReading(true)} title={L("打开看看", "Open to read")}>
          <FileText />
          <span className="conv-attach-name">{a.name}</span>
          {version && version.n > 1 && <span className="conv-attach-version">{L(E`第 ${version.n} 版`, E`v${version.n}`)}</span>}
          <span className="conv-attach-size">{bytes(a.size)}</span>
          <Eye className="conv-attach-go" />
        </button>
        <FilePreview hubId={hubId} file={a} version={version} open={reading} onOpenChange={setReading} />
      </>
    );
  }
  return <SaveRow hubId={hubId} a={a} version={version} />;
}

/** A video, played in place: the system's own controls (play, seek, sound,
 *  full screen); only what it needs to start is read until you play it.
 *  Under it, its name and size, and saving it to Downloads. */
/** How long a video may sit loading after Play before it is read whole. */
const VIDEO_STALL_MS = 6000;

function VideoAttachment({ hubId, a, onFail }: { hubId: string; a: Attachment; onFail: () => void }) {
  const version = useVersion(a.file_id);
  const url = appApi.attachmentUrl(hubId, a.file_id);
  const [src, setSrc] = useState(url);
  const ref = useRef<HTMLVideoElement>(null);
  const whole = useRef<"no" | "reading" | "done">("no");
  const playAfter = useRef(false);
  const timer = useRef(0);
  const blobUrl = useRef("");
  useEffect(() => () => {
    window.clearTimeout(timer.current);
    if (blobUrl.current) URL.revokeObjectURL(blobUrl.current);
  }, []);
  // The system player reads a video in pieces, through the app's own
  // scheme; should it sit loading anyway, read the file whole (one request,
  // as saving it does) and play that.
  const readWhole = async (play: boolean) => {
    if (whole.current !== "no") return;
    whole.current = "reading";
    try {
      const res = await fetch(url);
      if (!res.ok) throw new Error(String(res.status));
      const blob = await res.blob();
      blobUrl.current = URL.createObjectURL(blob);
      playAfter.current = play;
      whole.current = "done";
      setSrc(blobUrl.current);
    } catch {
      whole.current = "done";
      onFail();
    }
  };
  const onPlay = () => {
    window.clearTimeout(timer.current);
    if (whole.current !== "no") return;
    timer.current = window.setTimeout(() => {
      const v = ref.current;
      if (v && v.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) void readWhole(true);
    }, VIDEO_STALL_MS);
  };
  const onReady = () => {
    window.clearTimeout(timer.current);
    if (playAfter.current) {
      playAfter.current = false;
      void ref.current?.play().catch(() => {});
    }
  };
  return (
    <figure className="conv-video" data-file={a.file_id}>
      <video ref={ref} src={src} controls preload="metadata" playsInline aria-label={a.name}
        onPlay={onPlay} onPlaying={onReady} onCanPlay={onReady}
        onError={() => { if (whole.current === "no") void readWhole(false); else if (whole.current === "done") onFail(); }} />
      <figcaption>
        <SaveRow hubId={hubId} a={a} version={version} plain />
      </figcaption>
    </figure>
  );
}

/** A file that is not text: click to save it to Downloads. */
function SaveRow({ hubId, a, version, plain }: { hubId: string; a: Attachment; version?: Version; plain?: boolean }) {
  const [state, setState] = useState<"idle" | "saving" | "saved" | "error">("idle");
  const [error, setError] = useState("");
  const save = async () => {
    if (state === "saving") return;
    setState("saving");
    try {
      await appApi.saveAttachment(hubId, a.file_id);
      setState("saved");
      window.setTimeout(() => setState("idle"), 2400);
    } catch (e) {
      const code = (e as { code?: string })?.code;
      setError(code === "not_found"
        ? L("拿不到这个文件了：可能已过期，或者工作区的 myco 版本太旧", "This file is not available: it may have expired, or the workspace's myco is too old")
        : (e as Error)?.message || L("没存下来", "Could not save it"));
      setState("error");
    }
  };
  return (
    <button type="button" className={cn("conv-attach", plain && "is-caption", state === "error" && "is-error")} onClick={() => void save()}
      title={state === "error" ? error : L("存到「下载」文件夹", "Save to Downloads")}>
      {!plain && <FileText />}
      <span className="conv-attach-name">{a.name}</span>
      {version && version.n > 1 && <span className="conv-attach-version">{L(E`第 ${version.n} 版`, E`v${version.n}`)}</span>}
      <span className="conv-attach-size">
        {state === "saving" ? <Loader2 className="att-spin" />
          : state === "saved" ? <><Check />{L("已存到「下载」", "Saved to Downloads")}</>
          : state === "error" ? L("没存下来", "Not saved")
          : bytes(a.size)}
      </span>
      {state === "idle" && <Download className="conv-attach-go" />}
    </button>
  );
}

