import { test, expect } from "@playwright/test";
import { spawn, type ChildProcess } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join } from "node:path";
import { createServer, connect, type Server } from "node:net";
import { createSocket, type Socket } from "node:dgram";

let dir: string, address: string, password: string, credential: string;
const suffix = process.platform === "win32" ? ".exe" : "";
let server: ChildProcess,
  client: ChildProcess,
  target: Server,
  udpTarget: Socket,
  targetPort: number;

async function launchServer() {
  server = spawn(resolve("..", "bin", `tunnelquay-server${suffix}`), [
    "-listen",
    "127.0.0.1:0",
    "-data-dir",
    join(dir, "server"),
  ]);
  let output = "";
  const collect = (b: Buffer) => {
    output += b.toString();
  };
  server.stdout!.on("data", collect);
  server.stderr!.on("data", collect);
  await expect
    .poll(
      () =>
        output
          .replace(/临时管理密码：\s+\S+/g, "临时管理密码：***")
          .replace(/客户端接入凭据：\s+\S+/g, "客户端接入凭据：***"),
      { timeout: 15000 },
    )
    .toMatch(/监听=127\.0\.0\.1:\d+/);
  address = output.match(/监听=(127\.0\.0\.1:\d+)/)![1];
  const temporary = output.match(/临时管理密码：\s+(\S+)/);
  if (temporary) password = temporary[1];
  credential = output.match(/客户端接入凭据：\s+(\S+)/)![1];
}

async function launchClient() {
  client = spawn(resolve("..", "bin", `tunnelquay-client${suffix}`), [
    "-connect",
    `tq://${credential}@${address}`,
    "-data-dir",
    join(dir, "client"),
  ]);
  let output = "";
  const collect = (b: Buffer) => {
    output += b.toString();
  };
  client.stdout!.on("data", collect);
  client.stderr!.on("data", collect);
  await expect.poll(() => output, { timeout: 15000 }).toContain("设备已接入");
}

test.beforeAll(async () => {
  dir = await mkdtemp(join(tmpdir(), "tunnelquay-browser-"));
  await launchServer();
  await launchClient();
  target = createServer((socket) => socket.pipe(socket));
  await new Promise<void>((resolve) => target.listen(0, "127.0.0.1", resolve));
  targetPort = (target.address() as { port: number }).port;
  udpTarget = createSocket("udp4");
  udpTarget.on("message", (message, source) => {
    udpTarget.send(message, source.port, source.address);
  });
  await new Promise<void>((resolve) =>
    udpTarget.bind(targetPort, "127.0.0.1", resolve),
  );
});

test.afterAll(async () => {
  client?.kill();
  server?.kill();
  target?.close();
  udpTarget?.close();
  await Promise.all(
    [client, server].filter(Boolean).map(
      (child) =>
        new Promise<void>((resolve) => {
          if (child.exitCode !== null) resolve();
          else child.once("exit", () => resolve());
        }),
    ),
  );
  if (dir) await rm(dir, { recursive: true, force: true });
});

test("真实设备、隧道管理、连接筛选及响应式布局", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.goto(`http://${address}`);
  await page.getByLabel("管理密码", { exact: true }).fill(password);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "修改临时密码" }),
  ).toBeVisible();
  await page.getByLabel("临时密码", { exact: true }).fill(password);
  await page
    .getByLabel("新密码", { exact: true })
    .fill("browser-test-password-123");
  await page.getByRole("button", { name: "保存密码" }).click();
  await expect(page.locator(".brand svg.brand-mark")).toBeVisible();
  await page.getByRole("radio", { name: "深色主题" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("radio", { name: "浅色主题" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.getByRole("link", { name: "设备", exact: true }).click();
  await expect(page.getByText("在线", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "接入设备", exact: true }).click();
  await expect(page.getByLabel("客户端命令")).toHaveValue(
    new RegExp(`tunnelquay-client -connect 'tq://\\S+@${address}'`),
  );
  await expect(
    page.getByLabel("一键下载并接入（Linux / macOS）"),
  ).toContainText("/api/client/install.sh?connect=");
  await expect(
    page.getByLabel("一键下载并接入（Windows PowerShell）"),
  ).toContainText("/api/client/binary?os=windows&arch=amd64");
  await page.getByText("systemd 常驻服务配置", { exact: true }).click();
  await expect(page.getByLabel("系统服务安装命令")).toHaveValue(
    new RegExp(
      `sudo tunnelquay-client -service install -connect 'tq://\\S+@${address}'`,
    ),
  );
  await expect(
    page.getByLabel("/etc/systemd/system/tunnelquay-client.service"),
  ).toContainText("Restart=always");
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("link", { name: "设置", exact: true }).click();
  await expect(page.getByLabel("客户端接入地址")).toHaveValue(address);
  await page.getByRole("button", { name: "保存设置" }).click();
  await expect(page.getByRole("button", { name: "已保存" })).toBeVisible();
  await page.getByRole("button", { name: "重置接入凭据" }).click();
  await page.getByRole("button", { name: "确认重置", exact: true }).click();
  await expect(page.getByRole("button", { name: "已重置凭据" })).toBeVisible();
  await page.getByRole("link", { name: "设备", exact: true }).click();
  await expect(page.getByText("在线", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "客户端升级", exact: true }).click();
  await expect(page.getByText("当前构建未配置正式发行验证公钥")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "发起升级", exact: true }),
  ).toBeDisabled();
  await page.getByText("发行包", { exact: true }).click();
  await expect(page.getByLabel("发行清单", { exact: true })).toBeVisible();
  await page.screenshot({
    path: "test-results/upgrade-desktop.png",
    fullPage: true,
  });
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await page.getByRole("button", { name: /重命名/ }).click();
  await page.getByLabel("设备名称").fill("本地设备");
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.getByText("本地设备", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "站点", exact: true }).click();
  await page.getByRole("link", { name: "配置站点域名后缀" }).click();
  await page.getByLabel("托管域名后缀").fill("apps.example.com");
  for (const label of ["本机 HTTPS 端口", "本机 HTTP 验证端口"]) {
    const listener = createServer();
    await new Promise<void>((resolve) =>
      listener.listen(0, "127.0.0.1", resolve),
    );
    const port = (listener.address() as { port: number }).port;
    await new Promise<void>((resolve) => listener.close(() => resolve()));
    await page.getByLabel(label).fill(String(port));
  }
  await page.getByRole("button", { name: "保存站点入口" }).click();
  await expect(
    page.getByRole("button", { name: "站点入口已保存" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "站点", exact: true }).click();
  await page.getByRole("button", { name: "新建站点" }).click();
  await page.getByLabel("域名前缀").fill("nas");
  await page
    .getByRole("searchbox", { name: "搜索设备端口" })
    .fill(String(targetPort));
  await page
    .getByRole("button", {
      name: new RegExp(`^选择 TCP 127\\.0\\.0\\.1:${targetPort} `),
    })
    .click();
  await expect(page.getByLabel("目标端口")).toHaveValue(String(targetPort));
  await page.getByLabel("启用站点").uncheck();
  await page.getByRole("button", { name: "保存站点" }).click();
  await expect(
    page.getByRole("link", { name: "nas.apps.example.com" }),
  ).toHaveAttribute("href", "https://nas.apps.example.com");
  await page.screenshot({
    path: "test-results/sites-desktop.png",
    fullPage: true,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "编辑 nas.apps.example.com" }).click();
  await expect(page.getByLabel("域名前缀")).toHaveValue("nas");
  await page.screenshot({
    path: "test-results/site-editor-mobile.png",
    animations: "disabled",
    fullPage: true,
  });
  expect(
    await page
      .getByRole("dialog")
      .evaluate((el) => el.scrollWidth <= el.clientWidth),
  ).toBe(true);
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "删除 nas.apps.example.com" }).click();
  await page.getByRole("button", { name: "删除站点", exact: true }).click();
  await expect(page.getByText("暂无站点", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "隧道", exact: true }).click();
  await page.getByRole("button", { name: "新建隧道", exact: true }).click();
  const endpointSearch = page.getByRole("searchbox", { name: "搜索设备端口" });
  const tcpEndpoint = page.getByRole("button", {
    name: new RegExp(`^选择 TCP 127\\.0\\.0\\.1:${targetPort} `),
  });
  const udpEndpoint = page.getByRole("button", {
    name: new RegExp(`^选择 UDP 127\\.0\\.0\\.1:${targetPort} `),
  });
  await endpointSearch.fill(String(targetPort));
  await expect(tcpEndpoint).toBeVisible();
  await expect(udpEndpoint).toBeVisible();
  await expect(tcpEndpoint.locator(".endpoint-process")).not.toHaveText("—");
  await page.screenshot({
    path: "test-results/discovery-desktop.png",
    fullPage: true,
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: "test-results/discovery-mobile.png",
    fullPage: true,
  });
  expect(
    await page
      .getByRole("dialog")
      .evaluate((element) => element.scrollWidth <= element.clientWidth),
  ).toBe(true);
  await page.setViewportSize({ width: 1440, height: 900 });
  await endpointSearch.press("ArrowDown");
  await expect(tcpEndpoint).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByLabel("名称", { exact: true })).toHaveValue(
    `TCP ${targetPort}`,
  );
  await expect(page.getByLabel("目标地址", { exact: true })).toHaveValue(
    "127.0.0.1",
  );
  await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue(
    String(targetPort),
  );
  await page.getByRole("button", { name: "从设备选择", exact: true }).click();
  await endpointSearch.fill(String(targetPort));
  await udpEndpoint.click();
  await expect(page.getByLabel("协议", { exact: true })).toHaveValue("udp");
  await page.getByLabel("名称", { exact: true }).fill("");
  await page.getByText("常用服务预设", { exact: true }).click();
  await page.getByRole("button", { name: "SSH (22)", exact: true }).click();
  await expect(page.getByLabel("名称", { exact: true })).toHaveValue("SSH");
  await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue("22");
  await page.getByLabel("名称", { exact: true }).fill("浏览器验收隧道");
  await page.getByRole("button", { name: "从设备选择", exact: true }).click();
  await endpointSearch.fill(String(targetPort));
  await tcpEndpoint.click();
  await page.getByRole("button", { name: "从设备选择", exact: true }).click();
  await expect(tcpEndpoint).toBeVisible();
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(tcpEndpoint).toBeVisible();
  await expect(page.getByLabel("名称", { exact: true })).toHaveValue(
    "浏览器验收隧道",
  );
  await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue(
    String(targetPort),
  );
  await page.getByRole("button", { name: "手动填写", exact: true }).click();
  await page.getByRole("button", { name: /填入当前 IP/ }).click();
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.getByText("监听就绪", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "克隆 浏览器验收隧道" }).click();
  await expect(page.getByLabel("名称", { exact: true })).toHaveValue(
    "浏览器验收隧道-副本",
  );
  await expect(endpointSearch).not.toBeVisible();
  await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue(
    String(targetPort),
  );
  await page.getByRole("button", { name: "从设备选择", exact: true }).click();
  await endpointSearch.fill(String(targetPort));
  await expect(
    tcpEndpoint.getByText("已有隧道", { exact: true }),
  ).toBeVisible();
  await expect(tcpEndpoint).toBeEnabled();
  await tcpEndpoint.click();
  await expect(page.getByLabel("名称", { exact: true })).toHaveValue(
    "浏览器验收隧道-副本",
  );
  await page.getByRole("button", { name: "取消", exact: true }).click();
  const tunnels = await page.request.get(`http://${address}/api/tunnels`);
  const data = await tunnels.json();
  const port = data[0].public_port;
  await new Promise<void>((resolve, reject) => {
    const socket = connect(port, "127.0.0.1", () =>
      socket.write("browser-data"),
    );
    socket.setTimeout(3000, () => {
      socket.destroy();
      reject(new Error("转发超时"));
    });
    socket.on("data", (b) => {
      if (b.toString() === "browser-data") {
        socket.end();
        resolve();
      }
    });
    socket.on("error", reject);
  });
  await page.getByRole("button", { name: "编辑 浏览器验收隧道" }).click();
  await page.getByLabel("协议", { exact: true }).selectOption("both");
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect
    .poll(async () => {
      const response = await page.request.get(`http://${address}/api/tunnels`);
      return (await response.json())[0].protocol;
    })
    .toBe("both");
  await Promise.all(
    [1, 2, 3].map(
      (source) =>
        new Promise<void>((resolve, reject) => {
          const socket = createSocket("udp4");
          const payload = Buffer.alloc(8192, source);
          const timeout = setTimeout(() => {
            socket.close();
            reject(new Error("UDP 回包超时"));
          }, 5000);
          socket.once("message", (reply) => {
            clearTimeout(timeout);
            socket.close();
            if (reply.equals(payload)) resolve();
            else reject(new Error("UDP 来源或内容不符"));
          });
          socket.once("error", (error) => {
            clearTimeout(timeout);
            socket.close();
            reject(error);
          });
          socket.send(payload, port, "127.0.0.1");
        }),
    ),
  );
  await page.screenshot({
    path: "test-results/tunnels-desktop.png",
    fullPage: true,
  });
  await page.getByRole("button", { name: "编辑 浏览器验收隧道" }).click();
  await page.getByLabel("名称", { exact: true }).fill("已编辑隧道");
  await page.getByRole("button", { name: "保存", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "已编辑隧道", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "已编辑隧道", exact: true }).click();
  await expect(page.locator("dialog.drawer[open]")).toBeVisible();
  await expect(page.getByText("可达", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "探测目标", exact: true }).click();
  await expect(page.getByText("可达", { exact: true })).toBeVisible();
  await page.getByRole("link", { name: "查看连接" }).click();
  await page.getByRole("tab", { name: "历史记录" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page
    .getByRole("button", { name: "浏览器验收隧道", exact: true })
    .click();
  await expect(page.locator("dialog.drawer[open]")).toBeVisible();
  await page.getByRole("button", { name: "关闭", exact: true }).click();
  await expect(page.locator("dialog.drawer[open]")).toHaveCount(0);
  await page.getByLabel("来源 IP", { exact: true }).fill("192.0.2.254");
  await page.getByRole("button", { name: "筛选", exact: true }).click();
  await expect(page.getByText("暂无连接记录")).toBeVisible();
  await page.getByRole("button", { name: "重置", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("link", { name: "隧道", exact: true }).click();
  await page.getByRole("switch", { name: "启用 已编辑隧道" }).uncheck();
  await expect(page.getByText("已停用", { exact: true })).toBeVisible();
  await page.getByRole("switch", { name: "启用 已编辑隧道" }).check();
  await expect(page.getByText("监听就绪", { exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.screenshot({
    path: "test-results/tunnels-mobile.png",
    fullPage: true,
  });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await page.getByRole("button", { name: "编辑 已编辑隧道" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.screenshot({
    path: "test-results/form-mobile.png",
    fullPage: true,
  });
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).not.toBeVisible();
  await page.getByRole("link", { name: "设备", exact: true }).click();
  await page
    .getByRole("button", { name: "撤销 本地设备 的身份", exact: true })
    .click();
  await page.getByRole("button", { name: "确认撤销", exact: true }).click();
  await expect(page.getByText("已撤销", { exact: true })).toHaveCount(1);
  await expect.poll(() => client.exitCode).toBe(1);
  await page.screenshot({
    path: "test-results/identity-revoked-mobile.png",
    fullPage: true,
  });
  await page
    .getByRole("button", { name: "删除 本地设备", exact: true })
    .click();
  await page.getByRole("button", { name: "确认删除", exact: true }).click();
  await expect(page.getByText("暂无设备", { exact: true })).toBeVisible();
  expect(errors).toEqual([]);
});

test("端口选择边界：设备切换、迟到响应与失败状态（模拟 API）", async ({
  page,
}) => {
  const devices = [
    {
      id: "first",
      name: "第一台设备",
      online: true,
      capabilities: ["endpoint-discovery-v1"],
    },
    {
      id: "second",
      name: "第二台设备",
      online: true,
      capabilities: ["endpoint-discovery-v1"],
    },
    { id: "old", name: "旧客户端", online: true, capabilities: ["tcp", "udp"] },
    {
      id: "offline",
      name: "离线设备",
      online: false,
      capabilities: ["endpoint-discovery-v1"],
    },
  ];
  let releaseFirst!: () => void;
  const held = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });
  let firstStarted = false;
  let firstReturned = false;
  let phase = "normal";
  let unsupportedRequests = 0;
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.route("**/api/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === "/api/auth/me")
      return route.fulfill({ json: { must_change_password: false } });
    if (path === "/api/version")
      return route.fulfill({ json: { version: "dev" } });
    if (path === "/api/devices") return route.fulfill({ json: devices });
    if (path === "/api/tunnels") return route.fulfill({ json: [] });
    if (path === "/api/settings")
      return route.fulfill({ json: { public_address: "127.0.0.1" } });
    if (path === "/api/devices/first/endpoints") {
      firstStarted = true;
      await held;
      await route.fulfill({
        json: {
          collected_at: new Date().toISOString(),
          endpoints: [
            {
              family: "ipv4",
              bind_address: "127.0.0.1",
              host: "127.0.0.1",
              port: 1111,
              protocol: "tcp",
              process_name: "迟到进程",
            },
          ],
          truncated: false,
        },
      });
      firstReturned = true;
      return;
    }
    if (path === "/api/devices/second/endpoints") {
      if (phase === "error")
        return route.fulfill({
          status: 502,
          json: { error: "读取设备端口失败：权限不足" },
        });
      const endpoints =
        phase === "empty"
          ? []
          : phase === "partial"
            ? [
                {
                  family: "ipv6",
                  bind_address: "::",
                  host: "::1",
                  port: 443,
                  protocol: "tcp",
                  process_name: "IPv6 服务",
                },
              ]
            : [
                {
                  family: "ipv4",
                  bind_address: "192.168.1.12",
                  host: "192.168.1.12",
                  port: 2222,
                  protocol: "udp",
                },
              ];
      return route.fulfill({
        json: {
          collected_at: new Date().toISOString(),
          endpoints,
          truncated: phase === "partial",
          warnings: phase === "partial" ? ["无法读取 UDP IPv6 端口"] : [],
        },
      });
    }
    unsupportedRequests++;
    return route.fulfill({ status: 404, json: { error: "不应请求该接口" } });
  });
  try {
    await page.goto(`http://${address}`);
    await page.getByRole("button", { name: "新建隧道", exact: true }).click();
    await expect.poll(() => firstStarted).toBe(true);
    await expect(
      page.getByText("正在读取设备端口…", { exact: true }),
    ).toBeVisible();
    await page.getByLabel("名称", { exact: true }).fill("保留名称");
    await page.getByLabel("设备", { exact: true }).selectOption("second");
    const endpoint = page.getByRole("button", {
      name: "选择 UDP 192.168.1.12:2222",
      exact: true,
    });
    await expect(endpoint).toBeVisible();
    await expect(endpoint.locator(".endpoint-process")).toHaveText("—");
    releaseFirst();
    await expect.poll(() => firstReturned).toBe(true);
    await expect(page.getByText("迟到进程", { exact: true })).toHaveCount(0);
    await endpoint.click();
    await expect(page.getByLabel("目标地址", { exact: true })).toHaveValue(
      "192.168.1.12",
    );
    await expect(page.getByLabel("协议", { exact: true })).toHaveValue("udp");
    await page.getByRole("button", { name: "从设备选择", exact: true }).click();
    await page
      .getByRole("searchbox", { name: "搜索设备端口" })
      .fill("不存在的服务");
    await expect(page.getByText("无匹配端口", { exact: true })).toBeVisible();
    await page.getByRole("searchbox", { name: "搜索设备端口" }).fill("");
    phase = "empty";
    await page.getByRole("button", { name: "刷新", exact: true }).click();
    await expect(
      page.getByText("未发现可选端口", { exact: true }),
    ).toBeVisible();
    await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue(
      "2222",
    );
    phase = "error";
    await page.getByRole("button", { name: "刷新", exact: true }).click();
    await expect(page.getByRole("alert")).toContainText(
      "读取设备端口失败：权限不足",
    );
    await expect(page.getByText("未发现可选端口", { exact: true })).toHaveCount(
      0,
    );
    phase = "partial";
    await page.getByRole("button", { name: "刷新", exact: true }).click();
    await expect(
      page.getByText("无法读取 UDP IPv6 端口", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("端口过多，列表已截断", { exact: true }),
    ).toBeVisible();
    await page
      .getByRole("button", { name: "选择 TCP [::]:443 IPv6 服务", exact: true })
      .click();
    await expect(page.getByLabel("目标地址", { exact: true })).toHaveValue(
      "::1",
    );
    await expect(page.getByLabel("目标端口", { exact: true })).toHaveValue(
      "443",
    );
    await expect(page.getByLabel("名称", { exact: true })).toHaveValue(
      "保留名称",
    );
    await page.getByLabel("设备", { exact: true }).selectOption("old");
    await expect(
      page.getByText("客户端不支持端口发现，请升级客户端或手动填写", {
        exact: true,
      }),
    ).toBeVisible();
    await page.getByLabel("设备", { exact: true }).selectOption("offline");
    await expect(
      page.getByText("设备离线，无法读取端口", { exact: true }),
    ).toBeVisible();
    await page.getByRole("button", { name: "手动填写", exact: true }).click();
    await expect(page.getByLabel("目标地址", { exact: true })).toBeFocused();
    await page.getByLabel("目标地址", { exact: true }).fill("nas.local");
    await expect(page.getByLabel("目标地址", { exact: true })).toHaveValue(
      "nas.local",
    );
    expect(unsupportedRequests).toBe(0);
    expect(errors).toEqual([]);
  } finally {
    releaseFirst();
  }
});
