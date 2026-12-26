import io
import tempfile
import unittest
from pathlib import Path
from zipfile import ZipFile

import portable as pack


class PortableTests(unittest.TestCase):
    def setUp(self):
        self.files = {pack.BINARY: b"executable", "试写/雨后散步.md": b"draft"}
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.archive = Path(self.temp.name) / "preview.zip"
        pack.write_zip(self.archive, self.files)

    def test_names_modes_and_repeatable_bytes(self):
        pack.check_zip(self.archive, self.files)
        copy = io.BytesIO()
        pack.write_zip(copy, dict(reversed(list(self.files.items()))))
        self.assertEqual(self.archive.read_bytes(), copy.getvalue())
        with ZipFile(copy) as z:
            self.assertTrue(z.getinfo("Viva-preview/试写/").flag_bits & 0x800)
            self.assertEqual(z.getinfo("Viva-preview/" + pack.BINARY).external_attr >> 16, 0o100755)

    def test_missing_utf8_bit_in_either_header(self):
        raw = self.archive.read_bytes()
        with ZipFile(self.archive) as z:
            entry = z.getinfo("Viva-preview/试写/雨后散步.md")
            central = raw.index(entry.filename.encode(), z.start_dir) - 46
        for high_byte in (entry.header_offset + 7, central + 9):
            damaged = bytearray(raw)
            damaged[high_byte] &= ~8
            with self.subTest(offset=high_byte), self.assertRaises(ValueError):
                pack.check_zip(io.BytesIO(damaged), self.files)

    def test_wrong_mode_unexpected_file_and_changed_content(self):
        raw = self.archive.read_bytes()
        with ZipFile(self.archive) as z:
            offset = raw.index(("Viva-preview/" + pack.BINARY).encode(), z.start_dir) - 46
        damaged = bytearray(raw)
        damaged[offset + 40] &= ~0o111
        with self.assertRaises(ValueError):
            pack.check_zip(io.BytesIO(damaged), self.files)
        for extra in ({"Recovered/note.md": b"private"}, {pack.BINARY: b"changed"}):
            buf = io.BytesIO()
            pack.write_zip(buf, {**self.files, **extra})
            with self.assertRaises(ValueError):
                pack.check_zip(buf, self.files)

    def test_guide_links_use_the_build_revision(self):
        revision = pack.command("git", "rev-parse", "HEAD")
        text = pack.guide(revision).decode()
        self.assertNotIn("](../", text)
        for path in ("src/lib/session.ts", "src/lib/background.ts", "src-tauri/src/history.rs",
                     "docs/architecture.md#local-persistence"):
            self.assertIn(f"](https://github.com/yuxino/Viva/blob/{revision}/{path})", text)
            target = pack.source(revision, path.split("#")[0])
            self.assertTrue(target)
            if "#" in path:
                self.assertIn(b"## Local persistence", target.splitlines())

    def test_extraction_rejects_non_executable_or_unexpected_files(self):
        root = Path(self.temp.name) / "unpacked"
        with ZipFile(self.archive) as z:
            z.extractall(root)
        binary = root / "Viva-preview" / pack.BINARY
        binary.chmod(0o644)
        with self.assertRaisesRegex(ValueError, "permissions"):
            pack.check_extraction(root, self.files, "test")
        binary.chmod(0o755)
        (root / "session.json").write_bytes(b"{}")
        with self.assertRaisesRegex(ValueError, "Unexpected"):
            pack.check_extraction(root, self.files, "test")

    def test_payload_excludes_local_profiles_and_uses_the_committed_sample(self):
        revision = pack.command("git", "rev-parse", "HEAD")
        build = Path(self.temp.name) / "build"
        app = "Viva Preview.app/Contents"
        allowed = {f"{app}/{path}" for path in (
            "Info.plist", "MacOS/VivaPreview", "_CodeSignature/CodeResources",
            "Resources/LICENSE.txt", "Resources/ThirdParty.txt", "Resources/Viva.icns")}
        for name in allowed | {"profile/session.json", "Recovered/note.md", "试写/雨后散步.md",
                               f"{app}/Resources/localstorage.sqlite3"}:
            (build / name).parent.mkdir(parents=True, exist_ok=True)
            (build / name).write_bytes(b"fixture")
        (build / app / "Resources/LICENSE.txt").write_bytes(pack.source(revision, "LICENSE"))
        notices = build / app / "Resources/ThirdParty.txt"
        notices.write_bytes(b"Go runtime\nmygo@fixture")
        files = pack.payload(build, revision)
        self.assertEqual(set(files), allowed | {"先读我.txt", "旧版备份与导入.md", "试写/雨后散步.md"})
        self.assertIn("雨停了", files["试写/雨后散步.md"].decode())
        self.assertIn(revision, files["先读我.txt"].decode())
        notices.write_bytes(b"")
        with self.assertRaisesRegex(ValueError, "license"):
            pack.payload(build, revision)
