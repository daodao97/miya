# 同步 Chrome Cookie

在 Mac 版 Miya 打开「设置 → 浏览器」，即可启用 Chrome Cookie 定时同步、设置间隔或断开当前 Chrome 用户配置。

## 安装 Chrome 扩展

在 Chrome 打开 `chrome://extensions`，开启「开发者模式」，选择「加载已解压的扩展程序」。选择源码中的 [扩展目录](../resources/darwin/chrome-cookie-export)，或 `Miya.app/Contents/Resources/chrome-cookie-export`。如果已经加载带固定 ID 的 **Miya Cookie Export**，更新后在扩展管理页重新加载即可。更早的无固定 ID 版本需要移除后重新加载。

## 定时同步

1. 在已安装的 Miya 打开「设置 → 浏览器」，启用 Chrome Cookie 同步，间隔默认 15 分钟，可改为 5、30 或 60 分钟。
2. 在要同步的普通 Chrome 用户配置中打开 **Miya Cookie Sync**，点击「授权定时同步」，按 Chrome 提示授权 Cookie 访问和本机连接。
3. 两个应用同时打开时，扩展按间隔通过本机连接同步 Cookie。Miya 显示连接和最近同步结果。

换用其他 Chrome 用户配置时，先在 Miya 断开当前连接，再在新配置中授权。要撤销此前在 Chrome 中授予的访问权限，可在扩展里点击「撤销同步授权」。

同步会更新同名、同域、同路径的 Cookie。Miya 中其余 Cookie 各自按有效期管理。分区 Cookie、无名称的 Cookie、隐身 Cookie 和其他站点数据无法迁移。依赖设备绑定或其他站点数据的网站可能要求在 Miya 重新登录。
