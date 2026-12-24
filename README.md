# macOS Fix

用 **Go + Wails 3** 构建的 macOS 诊断与修复工具。

[下载通用安装包](https://github.com/nbb2025/macos-fix/releases/latest) · [扬声器诊断流程](docs/speaker-diagnosis.md) · [通用剪贴板修复说明](docs/repair-process.md)

| 功能 | 可以做什么 |
| --- | --- |
| 扬声器修复 | 看输出设备、活动音频进程、Core Audio 超时和相关线程。定位到仍在输出的模拟器通话服务时，可一键释放该进程并复查。 |
| 通用剪贴板 | 检查接力和服务，按故障方向备份并重建发送或接收缓存，恢复备份，在另一台设备粘贴测试文字。 |

## 怎样找到杂音来源

1. 打开「扬声器修复」。如果正在出现杂音或断续，保持播放并点击「重新诊断」。
2. 看「如何判断」。有对应证据时会显示音频线程、输出路由、进程号、超时次数及开始和结束时间。遇到运行已久的模拟器，应用会按需补查较早的线程记录，最多回看 6 小时。展开「应用与音频进程」，可看 Antigravity 和 Gemini 是否在运行、是否正在输出。
3. 如果显示「一键修复」，点击后会重新核对进程身份，释放已定位的模拟器音频进程，再复查有没有新超时。执行会中断该进程正在处理的模拟音频或通话。
4. 重播出现问题的内容或播放测试音，再记录实际听感。日志复查与听感确认分别显示。

只有同时看到 App 正在输出和未归因的近期超时，才会提示可以退出该 App 做对照。能够关联到某个模拟器线程的记录即使已经结束，仍会出现在取样时间内的证据页面。

## 从 Clipboard Fix 升级

macOS Fix 继承 [Clipboard Fix](https://github.com/nbb2025/macos-clipboard-fix) 的提交历史。原功能在「通用剪贴板」中，备份和活动记录继续使用 `~/Library/Application Support/Clipboard Fix/state.json`。重建缓存前会在原目录保留备份，恢复时会保留原位置的新文件。macOS 可能请求允许应用通过访达改名。

所有诊断在本机完成。扬声器模块读取设备和进程状态及有限时间范围的系统日志，界面显示归纳后的证据。剪贴板模块读取缓存元数据，跨设备测试只使用自己生成的文字。导出的剪贴板摘要会将主目录替换成 `~`。

## 下载与源码构建

DMG 和 ZIP 均包含 Apple Silicon 与 Intel 架构。应用构建目标为 macOS 12 或更高版本，活动音频进程列表取决于系统提供的 Core Audio 接口。发布包使用临时签名，尚未经过 Apple 公证。

需要 macOS、Xcode Command Line Tools、Go 1.26.10、Node.js 24 和 npm。

```sh
git clone https://github.com/nbb2025/macos-fix.git
cd macos-fix
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0

wails3 task package:universal
bash scripts/package-macos.sh
go test -race ./...
go vet ./...
```

应用位于 `bin/macOS Fix.app`，安装包和校验值位于 `dist/`。开发时运行 `wails3 task dev`。命令行可用 `./bin/macos-fix --audio-diagnose-json` 查看扬声器摘要，或用 `--diagnose-json` 查看通用剪贴板诊断。两种命令行诊断均为只读。

GitHub Actions 对提交运行测试并打包。与应用版本一致的 `v*` 标签会发布 DMG、ZIP 和校验文件。
