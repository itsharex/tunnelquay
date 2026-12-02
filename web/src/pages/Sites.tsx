import { useState, type FormEvent } from "react";
import { Link } from "react-router-dom";
import { Pencil, Plus, Trash2 } from "lucide-react";
import {
  api,
  time,
  useLoad,
  type Device,
  type Site,
  type SiteSettings,
} from "../lib/api";
import { ConfirmModal, Empty, ErrorMessage, Modal } from "../components/common";
import { EndpointPicker } from "../components/EndpointPicker";
import { Button } from "../components/ui/button";

function certificateStatus(site: Site, device?: Device) {
  if (!site.enabled) return "已停用";
  if (device?.revoked) return "设备已撤销";
  if (site.expires)
    return Date.parse(site.expires) > Date.now() ? "有效" : "已过期";
  return site.cert_error ? "申请失败" : "申请中";
}

function SiteEditor({
  site,
  suffix,
  devices,
  close,
  saved,
}: {
  site?: Site;
  suffix: string;
  devices: Device[];
  close: () => void;
  saved: () => void;
}) {
  const [deviceId, setDeviceId] = useState(
    site?.device_id ??
      (
        devices.find((d) => d.online && !d.revoked) ??
        devices.find((d) => !d.revoked)
      )?.id ??
      "",
  );
  const [host, setHost] = useState(site?.host ?? "127.0.0.1");
  const [port, setPort] = useState(site?.target_port.toString() ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    const domain =
      site?.domain ??
      `${String(form.get("prefix")).trim().toLowerCase()}.${suffix}`;
    setBusy(true);
    setError("");
    try {
      await api(
        site ? `/sites/${site.domain}` : "/sites",
        site ? "PUT" : "POST",
        {
          domain,
          device_id: deviceId,
          host,
          target_port: Number(port),
          allow_cidrs: form.get("allow_cidrs"),
          enabled: form.has("enabled"),
        },
      );
      saved();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={site ? "编辑站点" : "新建站点"}
      close={() => {
        if (!busy) close();
      }}
    >
      <form onSubmit={submit} aria-labelledby="modal-title">
        <label>
          域名前缀
          <span className="site-domain-field">
            <input
              name="prefix"
              aria-label="域名前缀"
              required
              maxLength={63}
              pattern="[a-zA-Z0-9]([a-zA-Z0-9\-]*[a-zA-Z0-9])?"
              autoCapitalize="none"
              spellCheck={false}
              defaultValue={site?.domain.split(".")[0]}
              readOnly={!!site}
            />
            <span className="mono muted">.{suffix}</span>
          </span>
        </label>
        <label>
          设备
          <select
            name="device_id"
            aria-label="设备"
            value={deviceId}
            onChange={(e) => setDeviceId(e.target.value)}
            required
          >
            {devices.map((d) => (
              <option key={d.id} value={d.id} disabled={d.revoked}>
                {d.name}
                {d.revoked ? " · 已撤销" : d.online ? "" : " · 离线"}
              </option>
            ))}
          </select>
        </label>
        <EndpointPicker
          device={devices.find((d) => d.id === deviceId)}
          initiallyOpen={!site}
          tcpOnly
          targetInputId="site-host"
          onSelect={(item) => {
            setHost(item.host);
            setPort(String(item.port));
          }}
        />
        <div className="form-grid">
          <label>
            目标地址
            <input
              id="site-host"
              name="host"
              value={host}
              onChange={(e) => setHost(e.target.value)}
              required
            />
          </label>
          <label>
            目标端口
            <input
              name="target_port"
              type="number"
              min={1}
              max={65535}
              value={port}
              onChange={(e) => setPort(e.target.value)}
              required
            />
          </label>
        </div>
        <label>
          来源白名单
          <textarea
            name="allow_cidrs"
            defaultValue={site?.allow_cidrs}
            placeholder="IP 或 CIDR，留空允许所有来源"
          />
        </label>
        <label className="check-label">
          <input
            name="enabled"
            type="checkbox"
            defaultChecked={site?.enabled ?? true}
          />
          启用站点
        </label>
        <ErrorMessage message={error} />
        <footer>
          <Button
            type="button"
            variant="outline"
            onClick={close}
            disabled={busy}
          >
            取消
          </Button>
          <Button type="submit" disabled={busy}>
            {busy ? "正在保存…" : "保存站点"}
          </Button>
        </footer>
      </form>
    </Modal>
  );
}

export function Sites() {
  const sites = useLoad<Site[]>("/sites", []);
  const devices = useLoad<Device[]>("/devices", []);
  const settings = useLoad<SiteSettings | null>("/site-settings", null);
  const [editor, setEditor] = useState<Site | "new" | null>(null);
  const [remove, setRemove] = useState<Site | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const suffix = settings.data?.suffix;
  async function deleteSite() {
    if (!remove) return;
    setBusy(true);
    setError("");
    try {
      await api(`/sites/${remove.domain}`, "DELETE");
      sites.refresh();
      setRemove(null);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <header>
        <h1>
          HTTPS 站点 <span className="count">{sites.data.length}</span>
        </h1>
        <Button
          disabled={!suffix || !devices.data.some((d) => !d.revoked)}
          onClick={() => setEditor("new")}
        >
          <Plus size={15} />
          新建站点
        </Button>
      </header>
      <ErrorMessage message={sites.error || devices.error || settings.error} />
      {sites.data.length ? (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>域名</th>
                <th>设备 / 目标</th>
                <th>设备状态</th>
                <th>证书</th>
                <th>
                  <span className="sr-only">操作</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {sites.data.map((site) => (
                <tr key={site.domain}>
                  <td>
                    <a
                      className="mono text-button"
                      href={`https://${site.domain}`}
                      target="_blank"
                      rel="noreferrer"
                    >
                      {site.domain}
                    </a>
                  </td>
                  <td>
                    {devices.data.find((d) => d.id === site.device_id)?.name ??
                      site.device_id}
                    <div className="mono muted small">
                      {site.host.includes(":") ? `[${site.host}]` : site.host}:
                      {site.target_port}
                    </div>
                    {site.target_error && (
                      <div className="small error">{site.target_error}</div>
                    )}
                  </td>
                  <td>{site.device_online ? "在线" : "离线"}</td>
                  <td>
                    {!suffix
                      ? "入口已停用"
                      : certificateStatus(
                          site,
                          devices.data.find((d) => d.id === site.device_id),
                        )}
                    {site.expires && (
                      <div className="muted small">
                        到期 {time(site.expires)}
                      </div>
                    )}
                    {site.cert_error && (
                      <div className="error small">{site.cert_error}</div>
                    )}
                    {site.next_attempt && (
                      <div className="muted small">
                        下次尝试 {time(site.next_attempt)}
                      </div>
                    )}
                  </td>
                  <td>
                    <div className="actions">
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`编辑 ${site.domain}`}
                        disabled={!suffix}
                        onClick={() => setEditor(site)}
                      >
                        <Pencil size={15} />
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        aria-label={`删除 ${site.domain}`}
                        onClick={() => {
                          setError("");
                          setRemove(site);
                        }}
                      >
                        <Trash2 size={15} />
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <Empty loading={sites.loading || settings.loading}>
          {suffix ? (
            "暂无站点"
          ) : (
            <Link to="/settings#site-settings">配置站点域名后缀</Link>
          )}
        </Empty>
      )}
      {editor && suffix && (
        <SiteEditor
          site={editor === "new" ? undefined : editor}
          devices={devices.data}
          suffix={suffix}
          close={() => setEditor(null)}
          saved={() => {
            sites.refresh();
            setEditor(null);
          }}
        />
      )}
      {remove && (
        <ConfirmModal
          title="删除站点"
          description={
            <>
              {`删除 ${remove.domain} 并断开该站点的连接？`}
              {error && (
                <span className="error" role="alert">
                  {error}
                </span>
              )}
            </>
          }
          busy={busy}
          confirmText="删除站点"
          onConfirm={deleteSite}
          close={() => setRemove(null)}
        />
      )}
    </>
  );
}
