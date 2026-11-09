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
