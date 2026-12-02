import { useState, type FormEvent } from "react";
import { Check, Loader2 } from "lucide-react";
import {
  api,
  useLoad,
  type Settings as SettingsData,
  type SiteSettings,
} from "../lib/api";
import { Button } from "../components/ui/button";
import { ConfirmModal, ErrorMessage } from "../components/common";

function SiteEntrySettings() {
  const settings = useLoad<SiteSettings | null>("/site-settings", null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const next = await api<SiteSettings>("/site-settings", "PUT", {
        suffix: data.get("suffix"),
        https_port: Number(data.get("https_port")),
        http_port: Number(data.get("http_port")),
      });
      settings.setData(next);
      setSaved(true);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <section id="site-settings">
      <h2 id="site-entry-heading">HTTPS 站点入口</h2>
      <ErrorMessage message={error || settings.error} />
      {settings.data && (
        <form
          aria-labelledby="site-entry-heading"
          onSubmit={save}
          onChange={() => setSaved(false)}
        >
          <label>
            托管域名后缀
            <input
              name="suffix"
              placeholder="apps.example.com"
              defaultValue={settings.data.suffix}
              autoCapitalize="none"
              spellCheck={false}
            />
          </label>
          <div className="form-grid">
            <label>
              本机 HTTPS 端口
              <input
                name="https_port"
                type="number"
                min={1}
                max={65535}
                required
                defaultValue={settings.data.https_port}
              />
            </label>
            <label>
              本机 HTTP 验证端口
              <input
                name="http_port"
                type="number"
                min={1}
                max={65535}
                required
                defaultValue={settings.data.http_port}
              />
            </label>
          </div>
          <small className="muted">
            配置后缀将启用自动证书，并接受{" "}
            <a
              href="https://letsencrypt.org/repository/"
              target="_blank"
              rel="noreferrer"
            >
              Let’s Encrypt 订户协议
            </a>
            。
          </small>
          <Button type="submit" variant="outline" disabled={busy}>
            {busy ? "正在保存…" : saved ? "站点入口已保存" : "保存站点入口"}
          </Button>
        </form>
      )}
    </section>
  );
}

export function Settings() {
  const settings = useLoad<SettingsData | null>("/settings", null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [rotated, setRotated] = useState(false);
  const [confirmRotate, setConfirmRotate] = useState(false);
  const [passwordError, setPasswordError] = useState("");
  const [passwordSaved, setPasswordSaved] = useState(false);
  async function save(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const data = new FormData(e.currentTarget);
    setBusy(true);
    setError("");
    try {
      await api("/settings", "PUT", {
        public_address: data.get("public_address"),
        port_min: Number(data.get("port_min")),
        port_max: Number(data.get("port_max")),
      });
      setSaved(true);
      settings.refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  async function rotateCredential() {
    setBusy(true);
    setError("");
    setRotated(false);
    try {
      const next = await api<SettingsData>("/settings/credential", "POST");
      settings.setData(next);
      setRotated(true);
      setConfirmRotate(false);
    } catch (e) {
      setError((e as Error).message);
      setConfirmRotate(false);
    } finally {
      setBusy(false);
    }
  }
  async function password(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const data = new FormData(form);
    setPasswordError("");
    try {
      await api("/auth/password", "POST", {
        current: data.get("current"),
        password: data.get("password"),
      });
      setPasswordSaved(true);
      form.reset();
    } catch (e) {
      setPasswordError((e as Error).message);
    }
  }
  return (
    <>
      <header>
        <h1>设置</h1>
      </header>
      <ErrorMessage message={settings.error} />
      <div className="settings-sections">
        {settings.data && (
          <section>
            <h2>接入与端口</h2>
            <form onSubmit={save} onChange={() => setSaved(false)}>
              <label>
                客户端接入地址
                <input
                  name="public_address"
                  defaultValue={
                    settings.data.public_address ||
                    settings.data.suggested_address ||
                    ""
                  }
                  placeholder="203.0.113.10:7000"
                  required
                />
              </label>
              <div className="form-grid">
                <label>
                  自动端口起始
                  <input
                    name="port_min"
                    type="number"
                    min={1}
                    max={65535}
                    defaultValue={settings.data.port_min}
                    required
                  />
                </label>
                <label>
                  自动端口结束
                  <input
                    name="port_max"
                    type="number"
                    min={1}
                    max={65535}
                    defaultValue={settings.data.port_max}
                    required
                  />
                </label>
              </div>
              <ErrorMessage message={error} />
              <div className="actions">
                <Button type="submit" disabled={busy}>
                  {busy ? (
                    <Loader2 size={14} className="spin" />
                  ) : saved ? (
                    <Check size={14} className="icon-pop" />
                  ) : null}
                  {busy ? "正在保存…" : saved ? "已保存" : "保存设置"}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy}
                  onClick={() => setConfirmRotate(true)}
                >
                  {rotated && <Check size={14} className="good icon-pop" />}
                  {rotated ? "已重置凭据" : "重置接入凭据"}
                </Button>
              </div>
            </form>
          </section>
        )}
        <SiteEntrySettings />
        <section>
          <h2>管理密码</h2>
          <form onSubmit={password} onChange={() => setPasswordSaved(false)}>
            <label>
              当前密码
              <input
                name="current"
                type="password"
                required
                autoComplete="current-password"
              />
            </label>
            <label>
              新密码
              <input
                name="password"
                type="password"
                required
                minLength={12}
                maxLength={72}
                autoComplete="new-password"
              />
            </label>
            <ErrorMessage message={passwordError} />
            <Button type="submit" variant="outline">
              {passwordSaved && <Check size={14} className="good icon-pop" />}
              {passwordSaved ? "已修改" : "修改密码"}
            </Button>
          </form>
        </section>
      </div>
      {confirmRotate && (
        <ConfirmModal
          title="重置接入凭据"
          description="重置接入凭据后，旧接入命令将无法登记新设备，已登记设备保持正常重连。"
          confirmText="确认重置"
          busy={busy}
          onConfirm={rotateCredential}
          close={() => setConfirmRotate(false)}
        />
      )}
    </>
  );
}
