"""Run after build.sh. Include only known Windows and Docker distribution files."""
from hashlib import sha256
from pathlib import Path
import sys
from zipfile import ZipFile, ZIP_DEFLATED

out = Path(sys.argv[1] if len(sys.argv) > 1 else "dist")
out.mkdir(parents=True, exist_ok=True)
name = "PrintBridge-Windows-1.2.0"
payload = {doc: Path(doc) for doc in ("LICENSE", "licenses/Go.txt", "README.md", "Test-Page.pdf")}
for item in ("setup.sh", "Dockerfile", "compose.yaml", "Caddyfile", ".dockerignore",
             "empty/.keep", "bin/relay-amd64", "bin/relay-arm64"):
    payload["deploy/" + item] = Path("deploy", item)
for arch in ("amd64", "arm64"):
    path = "windows-" + arch + "/PrintBridge.exe"
    payload["clients/" + path] = Path("dist", path)
for script in ("Start.cmd", "Login.cmd"):
    payload[script] = Path("packaging", script)
payload["先读我.txt"] = Path("packaging/quickstart.txt")
checksums = []
archive = out / (name + ".zip")


def contents(src):
    if src.suffix in (".cmd", ".txt") and src.parent.name == "packaging":
        data = src.read_text(encoding="utf-8").replace("\n", "\r\n")
        return data.encode("utf-8-sig" if src.suffix == ".txt" else "ascii")
    return src.read_bytes()


with ZipFile(archive, "w", compression=ZIP_DEFLATED, compresslevel=6) as z:
    for dest, src in payload.items():
        data = contents(src)
        checksums.append(f"{sha256(data).hexdigest()}  {dest}\n")
        if src.parent.name == "packaging":
            z.writestr(name + "/" + dest, data)
        else:
            z.write(src, name + "/" + dest)
    z.writestr(name + "/SHA256SUMS", "".join(checksums))
with ZipFile(archive) as z:
    assert z.testzip() is None
    for dest, src in payload.items():
        assert z.read(name + "/" + dest) == contents(src)
    print("Verified", len(payload), "files")

# Extract directly into an existing release directory. Leave the NAS files
# and any custom launchers alone. The old shortcut targets stay valid.
update = out / "PrintBridge-Update-1.2.0.zip"
with ZipFile(update, "w", compression=ZIP_DEFLATED, compresslevel=6) as z:
    for dest, src in payload.items():
        if dest.startswith("clients/") or dest in ("LICENSE", "licenses/Go.txt"):
            z.write(src, dest)
with ZipFile(update) as z:
    assert z.testzip() is None
    for arch in ("amd64", "arm64"):
        binary = z.read(f"clients/windows-{arch}/PrintBridge.exe")
        # PE optional header, Subsystem = IMAGE_SUBSYSTEM_WINDOWS_GUI
        offset = int.from_bytes(binary[60:64], "little") + 24 + 68
        assert binary[offset:offset+2] == bytes([2, 0])
    print("Verified GUI update", update)
