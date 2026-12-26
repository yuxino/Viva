# Viva Preview · MyGo

This independent preview leaves the Tauri application, updater and installer intact. It uses Go 1.27.5 and [MyGo](https://github.com/egoist/mygo/tree/a434f550fd379b2f76cfb52b844f864c62bdc743) under the MIT license. The window, text buffer, Markdown reader, diff and workspace watcher are native MyGo components. There is no remote document service. Changes you save are real writes to your selected files. Start with a disposable folder.

## Run from this directory

```sh
go test ./...
go vet ./...
go run . /absolute/path/to/sample-notes
go test -run '^$' -bench . -benchmem . ./internal/library
```

For a local Mac bundle run `bash packaging/mac.sh "$PWD/out"` with a new output directory. The ad-hoc signature is for local testing. There is no Developer ID signing or notarization. The preview has its own bundle ID, app.yuxino.viva.preview. To isolate even the preview settings, set VIVA_PREVIEW_HOME to an absolute directory outside the sample folder. Only a build given the explicit viva_qa tag imports MyGo automation. Do not ship that build.

## Try one workflow

1. Open a test folder. Pick a note or use Cmd/Ctrl+N. Cmd/Ctrl+P searches filenames, Shift+Cmd/Ctrl+F searches the folder, and Shift+Cmd/Ctrl+L opens the outline.
2. Use Cmd/Ctrl+1 through 4 to switch among writing, source, split and reading modes. They share one text buffer. Active lines keep their Markdown. For documents over 1 MiB the editor uses source mode. Inline decorations stop above 512 KiB or 5,000 lines.
3. Save with Cmd/Ctrl+S. Edit the file from another program. A clean buffer reloads. Compare the previous text with **Before reload**. Now type without saving and change the same file outside Viva. Use **Review changes → Keep both** and supply an unused relative path. The copy retains the reviewed draft even if the original reloads again. Save it or choose **Discard copy** before quitting or changing folders. Verify each file separately.
4. Use Shift+Cmd/Ctrl+H and choose a saved version. Restoring it changes the draft. Save to change the file. Undo reverses text edits. If a restore also changed BOM or line endings, **Revert file format** reverses that choice independently.
5. See [backup migration](internal/migrate/README.md) before attempting to import. Preview uses distinct settings and history. The selected workspace itself is shared with other editors. A profile switch does not revert saved files.

## Evaluation scope

The macOS and Windows workflow builds the preview separately. The stable release workflow continues to package the existing app. Test real IME candidate windows, window focus, installer upgrades, renderer behavior and rollback on target hardware before considering a stable change. The synthetic benchmarks cover a 4.5 MiB document and 10,000 small files. Layout measurements use a MyGo test surface and exclude disk reads, platform startup and GPU presentation.

On macOS, replacing a note preserves Finder tags, FinderInfo and Finder comments when supported. An independent copy does not inherit them. Other extended attributes, access control lists and simultaneous saves from independent applications are outside this preview’s guarantees.

Settings and session restore are limited to one window. The preview has no production updater, background-image display, direct Windows LevelDB import or complete parity with existing file management. Recovery writes private copies on a system end-session callback, with no guarantee for power loss or process termination.

## 中文

这是独立的 MyGo 预览版。原版安装器、更新通道与设置保持不变。两版打开同一个文件时，保存会改动磁盘上的正文。第一次试用请复制一份文件夹。需要旧配置时先阅读[迁移说明](internal/migrate/README.md)。

在测试文件夹里试写，按 Cmd/Ctrl + 1 至 4 切换视图。保存后在另一款编辑器修改同一文件，回到 Viva 查看刷新前版本。接着保留一段未存草稿，再在外部改同一行。点「审阅差异 → 保留两份」，分别核对两份正文。恢复历史只会先得到草稿。格式更改可以单独撤销。

在支持的 macOS 卷上，保存会保留 Finder 标签、FinderInfo 和 Finder 注释。独立副本不会继承。其他扩展属性、访问控制列表和多个程序在同一瞬间写入的情况仍有风险。

当前为单窗口，超过 1 MiB 的文件使用源码模式。暂不提供正式更新、自定义背景显示、Windows LevelDB 直接导入及全部旧版文件管理操作。Mac 本地临时签名未经 Apple 公证。真实输入法、目标设备和升级回退仍需单独验收。
