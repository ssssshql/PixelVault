import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import Hls from "hls.js";
import { cloudHlsUrl, cloudMediaUrl, go, type CloudMediaItem } from "./bindings";
import { MESSAGES, type Lang } from "./i18n";

type Quality = "original" | "highest" | "auto";
type Props = { item: CloudMediaItem; lang: Lang; tools: HTMLDivElement | null };

function preferredQuality(): Quality {
  const saved = localStorage.getItem("pv_video_quality");
  return saved === "highest" || saved === "auto" ? saved : "original";
}

// HLS levels are ordered by bandwidth, which need not match pixel count.
function highestLevel(levels: Hls["levels"]): number {
  let best = 0;
  levels.forEach((level, i) => {
    const current = levels[best];
    const pixels = level.width * level.height;
    const bestPixels = current.width * current.height;
    if (pixels > bestPixels || (pixels === bestPixels && level.bitrate > current.bitrate)) best = i;
  });
  return best;
}

export default function CloudVideo({ item, lang, tools }: Props) {
  const { mediaKey, sizeBytes } = item;
  const t = MESSAGES[lang];
  const ref = useRef<HTMLVideoElement>(null);
  const resume = useRef({ time: 0, paused: false });
  const [attempt, setAttempt] = useState(() => ({ quality: preferredQuality(), fallback: false }));
  const [state, setState] = useState<"loading" | "original" | "ready" | "failed">("loading");
  const [progress, setProgress] = useState("");
  const [resolution, setResolution] = useState("");

  function selectQuality(quality: Quality) {
    localStorage.setItem("pv_video_quality", quality);
    setAttempt({ quality, fallback: false });
  }

  useEffect(() => {
    const el = ref.current!;
    const api = go();
    if (!api) return;
    let disposed = false;
    const original = attempt.quality === "original";
    const { time, paused } = resume.current;
    let stream = "";
    let hls: Hls | null = null;
    let timer: number | undefined;
    let poll: number | undefined;
    setState("loading");
    setProgress("");
    setResolution("");

    const stop = () => {
      if (disposed) return;
      disposed = true;
      if (el.readyState >= 1 && !el.ended) {
        resume.current = { time: el.currentTime, paused: el.error ? paused : el.paused };
      }
      window.clearTimeout(timer);
      window.clearInterval(poll);
      el.removeEventListener("error", fail);
      el.removeEventListener("canplay", ready);
      el.removeEventListener("waiting", waiting);
      el.removeEventListener("loadedmetadata", metadata);
      el.removeEventListener("resize", dimensions);
      hls?.destroy();
      el.pause();
      el.removeAttribute("src");
      el.load();
      if (stream) void api.CloseVideoStream(stream);
    };
    const fail = () => {
      if (disposed) return;
      stop();
      // Try the alternate source once, without changing the user's preference.
      if (!attempt.fallback && (!original || Hls.isSupported())) {
        setAttempt({ quality: original ? "highest" : "original", fallback: true });
      } else {
        setResolution("");
        setState("failed");
      }
    };
    const dimensions = () => {
      if (el.videoWidth && el.videoHeight) setResolution(`${el.videoWidth} × ${el.videoHeight}`);
    };
    const metadata = () => {
      dimensions();
      if (original && time > 0 && time < el.duration) el.currentTime = time;
    };
    const ready = () => {
      window.clearTimeout(timer);
      window.clearInterval(poll);
      dimensions();
      setState("ready");
    };
    const waiting = () => {
      window.clearTimeout(timer);
      window.clearInterval(poll);
      setState(original ? "original" : "loading");
      timer = window.setTimeout(fail, original ? 45000 : 18000);
      if (!original) return;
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
    const play = () => {
      if (!paused) void el.play().catch(() => {}); // Native controls handle blocked autoplay.
    };

    el.addEventListener("error", fail);
    el.addEventListener("canplay", ready);
    el.addEventListener("waiting", waiting);
    el.addEventListener("loadedmetadata", metadata);
    el.addEventListener("resize", dimensions);
    waiting();
    if (original) {
      api.OpenVideoStream(mediaKey, sizeBytes).then((url) => {
        if (disposed) {
          void api.CloseVideoStream(url);
          return;
        }
        stream = url;
        el.src = url;
        play();
      }).catch(fail);
    } else if (Hls.isSupported()) {
      const player = new Hls({
        autoStartLoad: false,
        capLevelToPlayerSize: false,
        maxBufferLength: 20,
        maxMaxBufferLength: 40,
        manifestLoadPolicy: {
          default: {
            maxTimeToFirstByteMs: 15000,
            maxLoadTimeMs: 15000,
            timeoutRetry: null,
            errorRetry: null,
          },
        },
      });
      hls = player;
      player.on(Hls.Events.ERROR, (_, data) => {
        if (data.fatal) fail();
      });
      player.on(Hls.Events.MANIFEST_PARSED, (_, { levels }) => {
        if (disposed) return;
        if (!levels.length) return fail();
        if (attempt.quality === "highest") {
          const top = highestLevel(levels);
          player.startLevel = top;
          player.loadLevel = top;
        }
        player.startLoad(time || -1);
        play();
      });
      player.attachMedia(el);
      player.loadSource(cloudHlsUrl(mediaKey));
    } else {
      fail();
    }
    return stop;
  }, [mediaKey, sizeBytes, attempt]);

  return (
    <>
      {tools && createPortal(
        <>
          {attempt.fallback && state !== "failed" && <span className="video-fallback">{t.videoFallback}</span>}
          {resolution && <span title={t.videoResolution}>{resolution}</span>}
          <select
            className="select-pill"
            title={t.videoQuality}
            aria-label={t.videoQuality}
            value={attempt.quality}
            onChange={(event) => selectQuality(event.target.value as Quality)}
          >
            <option value="original">{t.videoOriginal}</option>
            <option value="highest">{t.videoHighest}</option>
            <option value="auto">{t.videoAuto}</option>
          </select>
        </>,
        tools,
      )}
      <video ref={ref} poster={cloudMediaUrl(mediaKey, "thumbs")} controls preload="auto" playsInline />
      {state !== "ready" && (
        <div className="video-status" role="status">
          {state === "failed" ? (
            <>
              {t.videoFailed}
              <button
                className="btn btn-tonal"
                onClick={() => setAttempt({ quality: preferredQuality(), fallback: false })}
              >
                {t.videoRetry}
              </button>
            </>
          ) : state === "original" ? t.videoBuffering + progress : t.videoLoading}
        </div>
      )}
    </>
  );
}
