"""Run after build.sh. Only copy known files into the distribution."""
from hashlib import sha256
from pathlib import Path
import sys
from zipfile import ZipFile, ZIP_DEFLATED

out = Path(sys.argv[1] if len(sys.argv)>1 else "dist")
out.mkdir(parents=True, exist_ok=True)
payload = {}
for doc in ("LICENSE","licenses/Go.txt","README.md","Test-Page.pdf"):
    payload[doc]=Path(doc)
for item in ("setup.sh","Dockerfile","compose.yaml","Caddyfile",".dockerignore","empty/.keep","bin/relay-amd64","bin/relay-arm64"):
    payload["deploy/"+item]=Path("deploy",item)
for system in ("windows","linux","darwin"):
    for arch in ("amd64","arm64"):
        target=system+"-"+arch
        binary="PrintBridge.exe" if system=="windows" else "PrintBridge"
        folder="clients/"+target.replace("darwin","macOS")+"/"
        payload[folder+binary]=Path("dist",target,binary)
        if system=="darwin":
            payload[folder+"Start.command"]=Path("Start.command")
name="PrintBridge-1.0"
checksums=[]
with ZipFile(out/(name+".zip"),"w",compression=ZIP_DEFLATED,compresslevel=6) as z:
    for dest,src in payload.items():
        checksums.append(f"{sha256(src.read_bytes()).hexdigest()}  {dest}\n")
        z.write(src,name+"/"+dest)
    z.writestr(name+"/SHA256SUMS","".join(checksums))
    z.writestr(name+"/先读我.txt", "\ufeff印桥 1.0  ·  三步开始\r\n\r\n1. 将 deploy 完整上传到装有 Docker 的公网 Linux 服务器，在该目录执行 sh setup.sh 你的域名。\r\n2. 两台电脑从 clients 选择对应版本，解压再运行。Intel 和 AMD 选 amd64，苹果 M 系列选 macOS-arm64。\r\n3. 两端填写同一地址、令牌和文件密钥。接收端勾选实体打印机，发送端选 Test-Page.pdf 测试。\r\n\r\n详细说明见 README.md，可用文本编辑器打开。")
with ZipFile(out/(name+".zip")) as z:
    assert z.testzip() is None
    for dest,src in payload.items():
        assert z.read(name+"/"+dest)==src.read_bytes()
    print("Verified",len(payload),"files")
