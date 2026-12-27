# Miya 服务器版

Linux 服务器运行 `miya -serve`，电脑端和手机端通过 Tailcat 配对连接，无需 Tailscale 客户端或公网入站端口。

## 构建与安装

在源码目录构建（glibc Linux，不支持 Alpine/musl）：

```sh
./scripts/build-server.sh amd64   # 或 arm64
```

将 `build/server/linux-<arch>/` 复制到服务器，以已登录 Agent CLI 的普通用户安装：

```sh
cd linux-amd64
sha256sum -c SHA256SUMS
./install-server.sh /home/me/projects/example
loginctl enable-linger "$(id -un)"
systemctl --user status miya.service
```

- 需要自定义环境变量时用 `systemctl --user edit miya.service` 添加 `Environment=`。
- 默认数据目录 `${XDG_CONFIG_HOME:-~/.config}/Miya`；自定义 `MIYA_DIR` 时管理命令需保持一致。
- 不使用 systemd 时可前台运行：`./miya -serve -data-dir "$HOME/.config/Miya" -workspace /home/me/projects/example`。

## 连接

在服务器查看连接码（文件权限 `0600`，等同该运行用户权限，仅提供给可信设备）：

```sh
~/.local/bin/miya -connection
```

电脑端通过工作空间菜单「添加远程工作空间…」或 `Miya -connect 'miya://connect?...'` 添加；手机端在添加桌面页粘贴同一连接码。

## 升级、排查与回滚

- **本地安装器升级**：重跑新包 `./install-server.sh`，旧二进制备份至 `~/.local/bin/miya.previous`，等待运行中任务与终端空闲后由 systemd 启动新版。
- **远程升级**：电脑端进入远程工作空间「设置 → 通用 → 当前工作空间的 Miya」触发，从官方 GitHub Release 下载校验后备份为 `miya.previous-*` 并在空闲后切换。
- **常用命令**：

```sh
systemctl --user status miya.service
journalctl --user -u miya.service -n 100 --no-pager
~/.local/bin/miya -restart-when-idle
```

- **回滚**：将 `miya.previous` 复制到临时文件后原子重命名覆盖 `~/.local/bin/miya`，再执行 `~/.local/bin/miya -restart-when-idle`。
