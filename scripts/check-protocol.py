"""只读校验框架消息和独立游戏的协议、注册与业务骨架；临时输出不进入项目。"""
from pathlib import Path
import os
import subprocess
import tempfile

root = Path(__file__).resolve().parents[1]
protoc = os.environ.get("PROTOC", "protoc")
go = os.environ.get("GO", "go")
with tempfile.TemporaryDirectory(prefix="game-protocol-") as temporary:
    output = Path(temporary) / "framework"
    output.mkdir()
    subprocess.run([
        protoc, f"--go_out={output}", "--go_opt=module=game.local/server",
        f"--go-grpc_out={output}", "--go-grpc_opt=module=game.local/server",
        "api/framework/v1/framework.proto",
    ], cwd=root, check=True)
    for generated in output.rglob("*.pb.go"):
        target = root / generated.relative_to(output)
        if not target.exists() or target.read_bytes() != generated.read_bytes():
            raise SystemExit(f"协议生成产物已过期：{target}；请运行 make generate-protocol")
    internal_output = Path(temporary) / "internal"
    internal_output.mkdir()
    subprocess.run([
        protoc, "-I", "examples/demo", f"--go_out={internal_output}",
        "--go_opt=module=example.local/demo", "--go-grpc_out=" + str(internal_output),
        "--go-grpc_opt=module=example.local/demo",
        "examples/demo/api/internal/v1/social.proto", "examples/demo/api/internal/v1/scene.proto",
    ], cwd=root, check=True)
    for generated in internal_output.rglob("*.pb.go"):
        target = root / "examples/demo" / generated.relative_to(internal_output)
        if not target.exists() or target.read_bytes() != generated.read_bytes():
            raise SystemExit(f"内部协议生成产物已过期：{target}；请运行 make generate-internal-protocol")
    tool = Path(temporary) / "protocolgen"
    subprocess.run([go, "build", "-o", str(tool), "./cmd/protocolgen"], cwd=root, check=True)
    for project in ("demo", "minimal"):
        subprocess.run([
            str(tool), "-config", f"examples/{project}/protocolgen.json",
            "-protoc", protoc, "-check",
        ], cwd=root, check=True)
print("三个 module 的协议生成结果一致（含业务注册和骨架）")
