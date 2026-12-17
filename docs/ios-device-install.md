# 不经 TestFlight，把 iOS 开发版装到真机

适用于任何 Xcode 项目：在一台 Mac 上编译、签名，直接装到连着这台 Mac 的 iPhone。
myco 的 iOS 应用就是这样经 Mac exec 节点装到测试机上的。下面的 `<…>` 都是占位符，
换成你自己的值；签名团队、设备标识这类值只写在 Mac 本机的脚本里，不进仓库、消息和日志。

开发版只能装在开发者账号里登记过的设备上。要发给其他人，用 TestFlight（见 [ios/README.md](../ios/README.md)）。

## 准备（一次）

1. Mac 上装 Xcode，并在 Xcode → Settings → Accounts 登录开发者账号。
2. 用数据线连 iPhone，解锁，在手机上点「信任此电脑」。之后可在 Xcode → Window → Devices and Simulators
   勾选 **Connect via network**，以后同一局域网内无线也能装。
3. 手机上打开 设置 → 隐私与安全性 → **开发者模式**，重启后确认。
4. 项目的 target 用自动签名（`CODE_SIGN_STYLE = Automatic`），bundle id 在账号里可注册。
5. 可选：`brew install libimobiledevice ideviceinstaller`，作为 USB 备用安装方式和看日志用。

## 找到设备

```bash
xcrun devicectl list devices        # 记下 Identifier 列：<DEVICE_ID>（CoreDevice 标识）
idevice_id -l                       # USB 连接时列出 <UDID>（libimobiledevice 用）
```

`devicectl` 里状态是 `available (paired)` 才能装；`unavailable` 多半是手机锁屏、没信任或不在同一网络。

## 编译、安装、启动

```bash
cd <项目目录>
xcodebuild build -project <App>.xcodeproj -scheme <SCHEME> \
  -destination 'generic/platform=iOS' \
  -derivedDataPath ~/build/dd-device \
  -allowProvisioningUpdates DEVELOPMENT_TEAM=<TEAM_ID>

APP=~/build/dd-device/Build/Products/Debug-iphoneos/<App>.app
xcrun devicectl device install app --device <DEVICE_ID> "$APP"
xcrun devicectl device process launch --terminate-existing --device <DEVICE_ID> <BUNDLE_ID>
```

`-allowProvisioningUpdates` 让 Xcode 自动登记设备、生成描述文件。覆盖安装会保留应用数据；不要为了绕开错误先卸载，卸载会删掉本地登录和数据。

USB 备用：`ideviceinstaller -u <UDID> install "$APP"`。看设备日志：`idevicesyslog -u <UDID> -p <进程名>`。

## 通过 myco exec 节点远程执行

在 Mac 上跑一个 myco exec 节点后，其他机器上的 agent 可以用 `myco exec --to <mac-node> --cmd '…'` 驱动它。
单条命令有约 60 秒的运行上限，而一次真机编译要几分钟，所以把编译和安装写成 Mac 上的脚本，在后台跑，
把输出和退出码写进文件，再轮询：

```bash
# Mac 上 ~/build/install-device.sh（团队和设备标识只写在这里）
#!/bin/bash
cd <项目目录> || exit 1
LOG=~/build/logs/device.log
APP=~/build/dd-device/Build/Products/Debug-iphoneos/<App>.app
xcodebuild build -project <App>.xcodeproj -scheme <SCHEME> -destination 'generic/platform=iOS' \
    -derivedDataPath ~/build/dd-device -allowProvisioningUpdates DEVELOPMENT_TEAM=<TEAM_ID> > "$LOG" 2>&1 \
  && xcrun devicectl device install app --device <DEVICE_ID> "$APP" >> "$LOG" 2>&1
echo $? > ~/build/logs/device.exit
```

```bash
# 远端：启动、轮询、看结果
myco exec --to <mac-node> --cmd 'rm -f ~/build/logs/device.exit; nohup caffeinate -dimsu ~/build/install-device.sh >/dev/null 2>&1 &'
until myco exec --to <mac-node> --cmd 'cat ~/build/logs/device.exit 2>/dev/null' | grep -qE '^[0-9]+$'; do sleep 45; done
myco exec --to <mac-node> --cmd 'cat ~/build/logs/device.exit; tail -30 ~/build/logs/device.log'
```

`caffeinate` 防止编译中途 Mac 休眠。日志可能含签名信息，只取需要的末尾几行，必要时先 `grep -v` 过滤，不要整份转发。

## 常见错误

| 现象 | 处理 |
| --- | --- |
| `devicectl` 找不到设备，或状态 `unavailable` | 解锁手机；确认已信任这台 Mac；无线时确认同一局域网，不行就插线 |
| `Developer Mode disabled` | 手机上打开开发者模式并重启 |
| `No Account for Team` / `No profiles for '<BUNDLE_ID>' were found` | Xcode 登录账号；加上 `-allowProvisioningUpdates` 和正确的 `DEVELOPMENT_TEAM` |
| `Device not registered` / 描述文件不含此设备 | 带 `-allowProvisioningUpdates` 再编一次让 Xcode 登记设备；免费账号有设备数量限制 |
| `errSecInternalComponent` / 钥匙串无法签名 | 远程会话里登录钥匙串是锁的：在 Mac 本机解锁一次，或在本机登录状态下运行节点 |
| 安装成功但打开时提示「不受信任的开发者」 | 设置 → 通用 → VPN与设备管理 → 信任该开发者 |
| `A valid provisioning profile for this executable was not found` | 描述文件过期或不含该设备：重新编译，不要拷旧的 .app |
| 安装报版本或签名不一致 | 手机上的版本来自别的签名（如 TestFlight）：换回同一签名，确实要换就先让用户确认再卸载 |
| `myco exec` 超时（退出 124） | 命令超过约 60 秒：改成后台脚本加轮询 |
