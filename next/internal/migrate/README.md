# Import a Viva 2.0.10 backup

## English

Save all drafts in Viva 2 and quit all its windows first. Keep a separate backup of your Markdown folder. To try the preview with copies of documents, simply open a copied folder without importing a profile.

### Prepare an offline backup

Create a new private folder outside the workspace. Include either or both of the following.

- **History** — Copy the complete `document-history-v1` directory from Viva’s app data folder. The default parent on macOS is `~/Library/Application Support/app.yuxino.viva/`. On Windows it is `%APPDATA%\app.yuxino.viva\`. Keep all the hashed subdirectories, metadata files and snapshots together.
- **Session and settings** — On macOS, in a backup of Viva’s WebKit website data for `app.yuxino.viva`, find the Viva origin’s `LocalStorage` directory. Copy its `localstorage.sqlite3` and accompanying `localstorage.sqlite3-wal` if present. The origin path varies. Use only a consistent backup taken after quitting Viva. A missing WAL can leave an apparently valid but out-of-date database. Do not copy an entire browser profile or grant new system permissions.

For a portable settings file, run the following from `next/` on a Mac with Go 1.27.5 and system SQLite. Choose an empty output folder beforehand. The command refuses to overwrite a file.

```sh
go run ./internal/migrate/cmd/export-viva \
  -from "/path/to/offline/LocalStorage" \
  -out "/path/to/Viva Backup/viva-settings.json"
```

The exporter reads a temporary copy of the selected database and retains only the six values listed below. When importing, use either the resulting JSON or the SQLite files in a given backup folder. Windows WebView2 LevelDB cannot be used as a WebKit database. The portable JSON and the history directory do not require WebKit. Keep them private because they can contain document paths and previous text.

### Review, import and switch back

1. Choose **Import Viva 2 backup…** on the Viva Preview welcome screen or in **Preferences**. Select the backup folder. Review the workspace name and tab and version counts. Cancel to leave the preview profile unchanged.
2. Confirm by choosing the original Markdown folder separately. The backup cannot authorize a folder. History keys are derived from the canonical absolute workspace path and the relative file path. Moving or renaming either breaks the association. With history alone, the preview checks that the selected folder has at least one version in the backup before creating a profile.
3. The app verifies the selection again and publishes an independent profile. A changed backup, invalid path, symlink, corrupt snapshot or existing destination stops the import. Existing profiles and original Markdown files remain untouched. Loading an earlier version opens a draft. Saving it changes the real file.
4. To switch back, resolve any unsaved edits, then choose **Preferences → Switch profile… → default** or quit Preview and reopen Viva 2. Switching profiles does not undo later changes saved to Markdown files. Leave the backup intact.

### Scope

The imported profile keeps the original local storage values for `viva.session.v2`, `viva.language`, `viva.theme`, `viva.sidebarWidth`, `viva.splitPosition` and `viva.background.settings.v1`. It preserves the full tab order and recent workspace list even if Preview opens only some tabs. Custom background metadata is retained. Image bytes in IndexedDB, unsaved buffers, window geometry and session data from secondary windows are outside the import. The exporter does not open workspaces, read other settings keys, or contact any network service.

Each history entry consists of an unmodified snapshot and its JSON metadata. The importer verifies the original scoped content hash, file size, UTF-8 and version identifier. It accepts up to 100 versions per document, 50,000 versions overall, 10 MiB per snapshot and 256 MiB of snapshot text. It refuses incomplete pairs instead of dropping individual versions. Use a clean backup if a copy is damaged. Never repair the installed app’s history in place.

## 中文

在 Viva 2 中保存全部草稿并退出所有窗口。请先另外备份 Markdown 文件夹。只想用副本试写时，可以直接打开复制的文件夹，跳过配置迁移。

### 准备离线备份

在工作区外新建一个私人文件夹，可准备以下任一项或同时准备两项。

- **本地历史** — 从 Viva 的应用数据目录复制整个 `document-history-v1` 文件夹，保留哈希子目录、元数据和快照。macOS 默认父目录为 `~/Library/Application Support/app.yuxino.viva/`，Windows 为 `%APPDATA%\app.yuxino.viva\`。
- **会话和设置** — 在 macOS 上，从 `app.yuxino.viva` 的 WebKit 网站数据备份中找到 Viva 对应的 `LocalStorage` 目录，复制 `localstorage.sqlite3` 及同目录下可能存在的 `localstorage.sqlite3-wal`。不同系统的目录层级可能不同。请用彻底退出 Viva 后的同一份备份，遗漏 WAL 可能导致读到旧设置。不需要复制整个浏览器配置或新增系统权限。

可以在装有 Go 1.27.5 和系统 SQLite 的 Mac 上，从 `next/` 目录运行上面的导出命令。先建好输出文件夹。工具只读取你指定的数据库副本，保留 Viva 的六个设置键，遇到同名文件会停止。放入备份文件夹时，`viva-settings.json` 和 SQLite 文件二选一。Windows WebView2 使用的 LevelDB 不能直接作为 WebKit 数据库导入。JSON 和历史文件夹不依赖 WebKit。备份含文件路径和以往的正文，请妥善保管。

### 确认与回退

1. 在 Viva Preview 的欢迎页或「偏好设置」中选择「导入 Viva 2 备份…」，选中备份目录，检查工作区、标签数和历史版本数。取消时不会更改当前配置。
2. 再单独选择原 Markdown 文件夹。备份中的路径不能直接授权读文件。历史记录按工作区的规范绝对路径和文档相对路径匹配，移动或改名后无法自动关联。仅导入历史时，会先确认备份中有该工作区的历史版本，再创建配置。
3. 确认后，应用会重新校验并创建独立配置。备份内容变化、非法路径、符号链接、损坏快照和同名目标都会阻止导入。已有配置和原始 Markdown 文件保持原样。打开历史版本会生成草稿，手动保存才会更改原文件。
4. 需要回退时，先处理未保存的编辑，在「偏好设置 → 切换配置…」里选择 `default`，或退出预览版并重新打开 Viva 2。切换配置不会撤销后来已写入磁盘的内容。请保留备份。

原始会话中的全部标签顺序和最近工作区会随设置保留，预览版可能只打开部分标签。自定义背景只保留元数据。IndexedDB 图片、未保存的草稿、窗口尺寸和独立新窗口的临时会话不在迁移范围内。版本限制为每篇 100 个、总计 50,000 个，单个快照至多 10 MiB，快照正文总计至多 256 MiB。遇到损坏或不成对的快照，请改用完整副本，避免直接修改旧应用的历史目录。

## Implementation references

The producer contract is in [session.ts](../../../src/lib/session.ts), [background.ts](../../../src/lib/background.ts), [history.rs](../../../src-tauri/src/history.rs) and [the persistence design](../../../docs/architecture.md#local-persistence). The macOS adapter follows WebKit’s [LocalStorageManager](https://github.com/WebKit/WebKit/blob/main/Source/WebKit/NetworkProcess/storage/LocalStorageManager.cpp), [SQLiteStorageArea](https://github.com/WebKit/WebKit/blob/main/Source/WebKit/NetworkProcess/storage/SQLiteStorageArea.cpp) and [SQLiteStatement](https://github.com/WebKit/WebKit/blob/main/Source/WebCore/platform/sql/SQLiteStatement.cpp).

Run `go test -race -count=1 ./internal/migrate/...` from `next/`. Fixtures use temporary files, synthetic history and generated WebKit-format SQLite data. These tests do not inspect a live user profile.
