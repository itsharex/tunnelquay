import { useEffect, useRef, useState } from "react";
import { Loader2, RefreshCw } from "lucide-react";
import {
  api,
  protocolName,
  type Device,
  type DeviceEndpoint,
  type EndpointSnapshot,
  type Tunnel,
} from "../lib/api";
import { ErrorMessage } from "./common";
import { Button } from "./ui/button";

export function EndpointPicker({
  device,
  tunnels = [],
  tcpOnly = false,
  targetInputId = "tunnel-host",
  initiallyOpen,
  onSelect,
}: {
  device?: Device;
  tunnels?: Tunnel[];
  tcpOnly?: boolean;
  targetInputId?: string;
  initiallyOpen: boolean;
  onSelect: (endpoint: DeviceEndpoint) => void;
}) {
  const [open, setOpen] = useState(initiallyOpen);
  const [query, setQuery] = useState("");
  const [snapshot, setSnapshot] = useState<EndpointSnapshot | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [revision, setRevision] = useState(0);
  const list = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const unavailable = !device
    ? "请选择设备"
    : device.revoked
      ? "设备身份已撤销"
      : !device.online
        ? "设备离线，无法读取端口"
        : !device.capabilities?.includes("endpoint-discovery-v1")
          ? "客户端不支持端口发现，请升级客户端或手动填写"
          : "";
  const deviceId = device?.id;
  const previousDeviceId = useRef(deviceId);

  useEffect(() => {
    if (previousDeviceId.current !== deviceId) {
      previousDeviceId.current = deviceId;
      setOpen(true);
      setQuery("");
    }
  }, [deviceId]);

  useEffect(() => {
    setSnapshot(null);
    setError("");
    if (unavailable || !open) return;
    const controller = new AbortController();
    setLoading(true);
    void api<EndpointSnapshot>(
      `/devices/${deviceId}/endpoints`,
      "GET",
      undefined,
      controller.signal,
    )
      .then((result) => {
        if (!controller.signal.aborted) setSnapshot(result);
      })
      .catch((e: Error) => {
        if (!controller.signal.aborted) setError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [deviceId, unavailable, open, revision]);

  const search = query.trim().toLowerCase();
  const items = (snapshot?.endpoints || []).filter(
    (item) =>
      (!tcpOnly || item.protocol === "tcp") &&
      `${item.bind_address} ${item.host} ${item.port} ${item.protocol} ${item.process_name || ""}`
        .toLowerCase()
        .includes(search),
  );

  return (
    <section className="endpoint-picker" aria-label="设备端口">
      <div className="label-row">
        <span>设备端口</span>
        <div className="actions">
          {open && !unavailable && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={loading}
              onClick={() => setRevision((value) => value + 1)}
            >
              <RefreshCw size={13} className={loading ? "spin" : ""} />
              刷新
            </Button>
          )}
          <button
            type="button"
            ref={toggle}
            className="text-button small"
            aria-expanded={open}
            aria-controls="device-endpoints"
            onClick={() => {
              setOpen(!open);
              if (open) document.getElementById(targetInputId)?.focus();
            }}
          >
            {open ? "手动填写" : "从设备选择"}
          </button>
        </div>
      </div>
      {open && (
        <div id="device-endpoints" className="endpoint-content">
          {unavailable ? (
            <p className="muted small" role="status">
              {unavailable}
            </p>
          ) : (
            <>
              <input
                type="search"
                aria-label="搜索设备端口"
                placeholder="搜索地址、端口或进程"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    list.current?.querySelector("button")?.focus();
                  }
                  if (e.key === "Enter") e.preventDefault();
                }}
              />
              {loading && (
                <p className="loading-inline muted small" role="status">
                  <Loader2 size={14} className="spin" />
                  正在读取设备端口…
                </p>
              )}
              <ErrorMessage message={error} />
              {!loading && !error && snapshot && (
                <>
                  <div
                    className="endpoint-list"
                    ref={list}
                    role="group"
                    aria-label="设备端口列表"
                  >
                    {items.map((item) => {
                      const address = item.bind_address.includes(":")
                        ? `[${item.bind_address}]:${item.port}`
                        : `${item.bind_address}:${item.port}`;
                      const mapped = tunnels.some(
                        (tunnel) =>
                          tunnel.device_id === deviceId &&
                          tunnel.host === item.host &&
                          tunnel.target_port === item.port &&
                          (tunnel.protocol === item.protocol ||
                            tunnel.protocol === "both"),
                      );
                      return (
                        <button
                          key={`${item.family}/${item.bind_address}/${item.port}/${item.protocol}`}
                          type="button"
                          className="endpoint-option"
                          aria-label={`选择 ${protocolName(item.protocol)} ${address} ${item.process_name || ""}`.trim()}
                          title={`目标 ${item.host}:${item.port}`}
                          onClick={() => {
                            onSelect(item);
                            setOpen(false);
                            toggle.current?.focus();
                          }}
                          onKeyDown={(e) => {
                            const next =
                              e.key === "ArrowDown"
                                ? e.currentTarget.nextElementSibling
                                : e.key === "ArrowUp"
                                  ? e.currentTarget.previousElementSibling
                                  : null;
                            if (next instanceof HTMLButtonElement) {
                              e.preventDefault();
                              next.focus();
                            }
                          }}
                        >
                          <span className="endpoint-main">
                            <span className="endpoint-process">
                              {item.process_name || "—"}
                            </span>
                            <span className="mono small muted">{address}</span>
                          </span>
                          <span className="endpoint-meta">
                            <span className="small">
                              {protocolName(item.protocol)}
                            </span>
                            {mapped && (
                              <span className="small muted">已有隧道</span>
                            )}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  {!items.length && (
                    <p className="muted small" role="status">
                      {search ? "无匹配端口" : "未发现可选端口"}
                    </p>
                  )}
                  {snapshot.warnings?.map((warning) => (
                    <p className="small warn" role="status" key={warning}>
                      {warning}
                    </p>
                  ))}
                  {snapshot.truncated && (
                    <p className="small warn" role="status">
                      端口过多，列表已截断
                    </p>
                  )}
                </>
              )}
            </>
          )}
        </div>
      )}
    </section>
  );
}
