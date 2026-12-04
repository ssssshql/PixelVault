import { useEffect, useRef, useState } from "react";
import { errText, go } from "./bindings";
import { IconClose, IconExternal, IconKey } from "./icons";

interface Props {
  open: boolean;
  onClose: () => void;
  onDone: () => void;
  notify: (text: string, error?: boolean) => void;
}

/**
 * Login dialog.
 *
 * The primary path is one click: an embedded WebView2 window opens on Google's
 * device-setup page and the token is read from its cookie jar automatically.
 * Pasting a token by hand stays available as a fallback for cases where the
 * embedded browser cannot complete (e.g. a policy that blocks it).
 */
export default function LoginDialog({ open, onClose, onDone, notify }: Props) {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [manual, setManual] = useState(false);
  const inputRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (open) {
      setToken("");
      setBusy(false);
      setManual(false);
    }
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !busy) onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, busy, onClose]);

  useEffect(() => {
    if (manual) {
      const t = window.setTimeout(() => inputRef.current?.focus(), 60);
      return () => window.clearTimeout(t);
    }
  }, [manual]);

  // The embedded window reports its outcome as an event, since the binding
  // returns immediately (it must not block the Wails UI thread).
  useEffect(() => {
    const rt = window.runtime;
    if (!open || !rt?.EventsOn) return;
    const off = rt.EventsOn("login:browser", (d) => {
      const x = d as { ok: boolean; error?: string };
      setBusy(false);
      if (x.ok) {
        notify("登录成功");
        onDone();
        onClose();
      } else {
        notify("登录失败：" + errText(x.error), true);
      }
    });
    return () => off && off();
  }, [open, notify, onDone, onClose]);

  if (!open) return null;

  async function browserLogin() {
    const api = go();
    if (!api || busy) return;
    setBusy(true);
    try {
      await api.LoginWithBrowser();
      // Outcome arrives via the login:browser event; busy stays true until then.
    } catch (e) {
      setBusy(false);
      notify("无法打开登录窗口：" + errText(e), true);
    }
  }

  async function pasteLogin() {
    const api = go();
    if (!api || busy) return;
    if (!token.trim()) {
      notify("先粘贴 oauth_token", true);
      return;
    }
    setBusy(true);
    try {
      await api.Login(token.trim());
      notify("登录成功");
      onDone();
      onClose();
    } catch (e) {
      notify("登录失败：" + errText(e), true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="scrim" onMouseDown={(e) => e.target === e.currentTarget && !busy && onClose()}>
      <div className="dialog" role="dialog" aria-modal="true" aria-labelledby="login-title">
        <div className="dialog-head">
          <h2 id="login-title">连接 Google 账号</h2>
          <button className="win-btn" onClick={onClose} disabled={busy} title="关闭">
            <IconClose size={18} />
          </button>
        </div>

        <div className="dialog-body">
          {!manual ? (
            <>
              <p className="hint" style={{ marginTop: 0 }}>
                点击下面的按钮，会弹出一个登录窗口。在里面登录 Google 账号并同意授权即可，
                <b>token 会自动读取，无需手动复制</b>。
              </p>
              <div className="login-hero">
                <button className="btn filled" onClick={browserLogin} disabled={busy}>
                  <IconExternal size={17} />
                  {busy ? "等待登录完成…" : "打开登录窗口"}
                </button>
                {busy && (
                  <p className="hint" style={{ marginTop: 10 }}>
                    登录窗口已打开。完成登录后它会自动关闭，请稍候…
                  </p>
                )}
              </div>
              <div className="divider" />
              <button className="btn text sm" onClick={() => setManual(true)} disabled={busy}>
                手动粘贴 oauth_token
              </button>
            </>
          ) : (
            <>
              <ol className="steps">
                <li>
                  <span className="step-num">1</span>
                  <div>
                    <p className="step-title">打开授权页并登录</p>
                    <a
                      className="btn outlined sm"
                      href="https://accounts.google.com/EmbeddedSetup"
                      target="_blank"
                      rel="noopener noreferrer"
                    >
                      <IconExternal size={15} /> accounts.google.com/EmbeddedSetup
                    </a>
                    <p className="hint" style={{ marginTop: 8 }}>
                      登录并点「我同意」后，<b>页面会停在等待状态、不会跳转</b>——这是正常的，不用等它。
                    </p>
                  </div>
                </li>
                <li>
                  <span className="step-num">2</span>
                  <div>
                    <p className="step-title">从 Cookie 复制 oauth_token</p>
                    <p className="hint">
                      按 <code>F12</code> → <b>Application</b> → <b>Cookies</b> →{" "}
                      <code>accounts.google.com</code>，找到 <code>oauth_token</code> 复制 Value。
                    </p>
                  </div>
                </li>
                <li>
                  <span className="step-num">3</span>
                  <div style={{ width: "100%" }}>
                    <p className="step-title">粘贴到这里</p>
                    <textarea
                      ref={inputRef}
                      className="textarea"
                      rows={3}
                      spellCheck={false}
                      placeholder="oauth2_4/..."
                      value={token}
                      onChange={(e) => setToken(e.target.value)}
                      disabled={busy}
                    />
                  </div>
                </li>
              </ol>
            </>
          )}
        </div>

        <div className="dialog-actions">
          {manual && (
            <button className="btn text" onClick={() => setManual(false)} disabled={busy}>
              返回
            </button>
          )}
          <button className="btn text" onClick={onClose} disabled={busy}>
            取消
          </button>
          {manual && (
            <button className="btn filled" onClick={pasteLogin} disabled={busy || !token.trim()}>
              <IconKey size={17} />
              {busy ? "验证中…" : "登录"}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
