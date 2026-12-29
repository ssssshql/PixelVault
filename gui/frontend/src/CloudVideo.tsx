import { useEffect, useRef, useState } from "react";
import Hls from "hls.js";
import { cloudHlsUrl, cloudMediaUrl, go, type CloudMediaItem } from "./bindings";
import { MESSAGES, type Lang } from "./i18n";

export default function CloudVideo({ item, lang }: { item: CloudMediaItem; lang: Lang }) {
  const { mediaKey, sizeBytes } = item;
  const t = MESSAGES[lang];
  const ref = useRef<HTMLVideoElement>(null);
  const [retry, setRetry] = useState(0);
  const [state, setState] = useState<"loading" | "original" | "ready" | "failed">("loading");
  const [progress, setProgress] = useState("");

  useEffect(() => {
    const el = ref.current!;
    const api = go();
    if (!api) return;
    let disposed = false;
    let original = false;
    let stream = "";
    let hls: Hls | null = null;
    let timer: number | undefined;
    let poll: number | undefined;
    setState("loading");
    setProgress("");

    const stop = () => {
      disposed = true;
      window.clearTimeout(timer);
      window.clearInterval(poll);
      el.removeEventListener("error", onError);
      el.removeEventListener("canplay", ready);
      el.removeEventListener("waiting", waiting);
      hls?.destroy();
      el.pause();
      el.removeAttribute("src");
      el.load();
      if (stream) void api.CloseVideoStream(stream);
    };
    const fail = () => {
      if (disposed) return;
      stop();
      setState("failed");
    };
    const ready = () => {
      window.clearTimeout(timer);
      window.clearInterval(poll);
      setState("ready");
    };
    const waiting = () => {
      window.clearTimeout(timer);
      window.clearInterval(poll);
      setState(original ? "original" : "loading");
      if (!original) {
        timer = window.setTimeout(useOriginal, 18000);
        return;
      }
      timer = window.setTimeout(fail, 45000);
      let lastBytes = 0;
      let lastTime = 0;
      poll = window.setInterval(async () => {
        if (!stream) return;
        const bytes = await api.VideoStreamBytes(stream).catch(() => 0);
        if (disposed || el.readyState >= 3) return;
        const now = performance.now();
        if (bytes > lastBytes) {
          window.clearTimeout(timer);
          timer = window.setTimeout(fail, 45000);
        }
        const rate = lastTime ? Math.round((bytes - lastBytes) * 1000 / (now - lastTime) / 1024) : 0;
        setProgress(bytes ? ` · ${(bytes / 1048576).toFixed(1)} MB${lastTime ? " · " + rate + " KB/s" : ""}` : "");
        lastBytes = bytes;
        lastTime = now;
      }, 1000);
    };
    const useOriginal = async () => {
      if (disposed || original) return;
      original = true;
      hls?.destroy();
      hls = null;
      waiting();
      try {
        const url = await api.OpenVideoStream(mediaKey, sizeBytes);
        if (disposed) {
          void api.CloseVideoStream(url);
          return;
        }
        stream = url;
        el.src = url;
        // Autoplay may be blocked. Keep native controls available for manual play.
        void el.play().catch(() => {});
      } catch {
        fail();
      }
    };
    const onError = () => {
      if (!original) void useOriginal();
      else if (stream) fail();
    };
    el.addEventListener("error", onError);
    el.addEventListener("canplay", ready);
    el.addEventListener("waiting", waiting);
    if (Hls.isSupported()) {
      hls = new Hls({
        capLevelToPlayerSize: true,
        maxBufferLength: 20,
        maxMaxBufferLength: 40,
        manifestLoadPolicy: { default: {
          maxTimeToFirstByteMs: 15000, maxLoadTimeMs: 15000, timeoutRetry: null, errorRetry: null,
        } },
      });
      hls.on(Hls.Events.ERROR, (_, data) => {
        if (data.fatal) void useOriginal();
      });
      hls.on(Hls.Events.MANIFEST_PARSED, () => void el.play().catch(() => {}));
      waiting();
      hls.attachMedia(el);
      hls.loadSource(cloudHlsUrl(mediaKey));
    } else {
      void useOriginal();
    }
    return () => { if (!disposed) stop(); };
  }, [mediaKey, sizeBytes, retry]);

  return (
    <>
      <video ref={ref} poster={cloudMediaUrl(mediaKey, "thumbs")} controls autoPlay playsInline />
      {state !== "ready" && (
        <div className="video-status" role="status">
          {state === "failed" ? (
            <>{t.videoFailed}<button className="btn btn-tonal" onClick={() => setRetry(n => n + 1)}>{t.videoRetry}</button></>
          ) : state === "original" ? t.videoBuffering + progress : t.videoLoading}
        </div>
      )}
    </>
  );
}
