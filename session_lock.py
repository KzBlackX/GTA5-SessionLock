#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
GTA Online 战局锁（市面上叫“加密战局 / 密码战局 / 单人战局”）的参考实现。

原理并不是加密，也不是防火墙锁房，而是往游戏目录写一个
    <游戏目录>/x64/data/startup.meta
把“密码”当作这个数据文件的原始字节的一部分。游戏启动时会把这类数据文件
算进自己的“内容指纹”并上报给 R* 匹配服务；指纹一致的人才会被匹配到同一个
战局，指纹不同的人连邀请都进不来。

所以：
  * 密码一样  -> 生成的 startup.meta 字节一样 -> 指纹一样 -> 同一个战局
  * 密码不同  -> 指纹不同 -> 永远遇不到
  * 删掉文件  -> 恢复公开战局匹配

对好友来说，真正需要同步的是**文件本身**（哈希一致），而不只是那串密码。
本工具用 `export` / `verify` 帮你保证两边文件逐字节一致。

用法：
    python session_lock.py status
    python session_lock.py enable --password my-room-2026
    python session_lock.py enable --random
    python session_lock.py export D:/share/startup.meta
    python session_lock.py verify D:/share/startup.meta
    python session_lock.py disable

仅供学习研究；修改游戏目录属于修改游戏文件，请自行评估 EULA / 封禁风险。
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import secrets
import shutil
import string
import sys
from pathlib import Path

# --------------------------------------------------------------------------
# 模板：这里的两处 @@KEY@@ 就是“密码”唯一出现的地方。
# 其余字节固定不变——因为指纹是按整份文件字节算的。
# 模板本身沿用社区长期使用的 startup.meta 结构；只要同一个战局里的人用的是
# 同一份模板（同一个工具版本），就能互相互通。
# --------------------------------------------------------------------------

LEGACY_TEMPLATE = """<?xml version="1.0" encoding="UTF-8"?>
<!--@@KEY@@-->
<CDataFileMgr__ContentsOfDataFileXml>
\t<disabledFiles />
\t<includedXmlFiles itemType="CDataFileMgr__DataFileArray" />
\t<includedDataFiles />
\t<dataFiles itemType="CDataFileMgr__DataFile">
\t  <Item>
\t   <filename>platform:/data/cdimages/scaleform_platform_pc.rpf</filename>
\t   <fileType>RPF_FILE</fileType>
\t  </Item>
\t  <Item>
\t   <filename>platform:/data/cdimages/scaleform_frontend.rpf</filename>
\t   <fileType>RPF_FILE_PRE_INSTALL</fileType>
\t  </Item>
\t </dataFiles>
\t<contentChangeSets itemType="CDataFileMgr__ContentChangeSet" />
\t<dataFiles itemType="CDataFileMgr__DataFile" />
\t<patchFiles />
</CDataFileMgr__ContentsOfDataFileXml>                     
<!--@@KEY@@-->"""

ENHANCED_TEMPLATE = """<?xml version="1.0" encoding="UTF-8"?>
<!--@@KEY@@-->
<CDataFileMgr__ContentsOfDataFileXml>
 <disabledFiles />
 <includedXmlFiles itemType="CDataFileMgr__DataFileArray" />
 <includedDataFiles />
 <dataFiles itemType="CDataFileMgr__DataFile">
  <Item>
   <filename>platform:/data/cdimages/scaleform_platform_pc.rpf</filename>
   <fileType>RPF_FILE</fileType>
   <registerAs />
   <locked value="false" />
   <loadCompletely value="false" />
   <overlay value="false" />
   <patchFile value="false" />
   <disabled value="false" />
   <persistent value="false" />
   <enforceLsnSorting value="true" />
   <contents />
   <installPartition>PARTITION_NONE</installPartition>
  </Item>
  <Item>
   <filename>platform:/data/cdimages/scaleform_frontend.rpf</filename>
   <fileType>RPF_FILE_PRE_INSTALL</fileType>
   <registerAs />
   <locked value="false" />
   <loadCompletely value="false" />
   <overlay value="false" />
   <patchFile value="false" />
   <disabled value="false" />
   <persistent value="false" />
   <enforceLsnSorting value="true" />
   <contents />
   <installPartition>PARTITION_NONE</installPartition>
  </Item>
  <Item>
   <filename>platform:/data/cdimages/scaleform_frontend_gen9.rpf</filename>
   <fileType>RPF_FILE_PRE_INSTALL</fileType>
   <registerAs />
   <locked value="false" />
   <loadCompletely value="false" />
   <overlay value="false" />
   <patchFile value="false" />
   <disabled value="false" />
   <persistent value="false" />
   <enforceLsnSorting value="true" />
   <contents />
   <installPartition>PARTITION_NONE</installPartition>
  </Item>
  <Item>
   <filename>platform:/levels/gta5/script/script.rpf</filename>
   <fileType>RPF_FILE_PRE_INSTALL</fileType>
   <registerAs />
   <locked value="false" />
   <loadCompletely value="false" />
   <overlay value="false" />
   <patchFile value="false" />
   <disabled value="false" />
   <persistent value="false" />
   <enforceLsnSorting value="true" />
   <contents />
   <installPartition>PARTITION_NONE</installPartition>
  </Item>
 </dataFiles>
 <contentChangeSets itemType="CDataFileMgr__ContentChangeSet" />
 <patchFiles />
 <allowedFolders />
</CDataFileMgr__ContentsOfDataFileXml>
<!--@@KEY@@-->"""

TEMPLATES = {"legacy": LEGACY_TEMPLATE, "enhanced": ENHANCED_TEMPLATE}

BACKUP_SUFFIX = ".sessionlock.bak"
KEY_RE = re.compile(r"^[A-Za-z0-9_.\-]{1,64}$")
KEY_IN_META_RE = re.compile(r"<!--([A-Za-z0-9_.\-]{1,64})-->")

C_OK, C_WARN, C_ERR, C_DIM, C_END = "\033[32m", "\033[33m", "\033[31m", "\033[2m", "\033[0m"


def _color_enabled() -> bool:
    if os.environ.get("NO_COLOR"):
        return False
    return sys.stdout.isatty() or os.environ.get("FORCE_COLOR") == "1"


def paint(text: str, color: str) -> str:
    return f"{color}{text}{C_END}" if _color_enabled() else text


def ok(msg: str) -> None:
    print(f"{paint('[+]', C_OK)} {msg}")


def warn(msg: str) -> None:
    print(f"{paint('[!]', C_WARN)} {msg}")


def err(msg: str) -> None:
    print(f"{paint('[-]', C_ERR)} {msg}", file=sys.stderr)


def dim(msg: str) -> None:
    print(paint(msg, C_DIM))


# --------------------------------------------------------------------------
# 定位游戏目录：截图里那个“游戏路径”要干的事
# --------------------------------------------------------------------------

def meta_path(game_dir: Path) -> Path:
    return game_dir / "x64" / "data" / "startup.meta"


def backup_path(game_dir: Path) -> Path:
    return game_dir / "x64" / "data" / ("startup.meta" + BACKUP_SUFFIX)


def is_game_dir(path: Path) -> bool:
    if not (path / "x64" / "data").is_dir():
        return False
    exes = ("GTA5.exe", "GTA5_Enhanced.exe", "PlayGTAV.exe", "GTAVLauncher.exe", "Launcher.exe")
    return any((path / exe).is_file() for exe in exes)


def edition_of(path: Path) -> str:
    if (path / "GTA5_Enhanced.exe").is_file() or "enhanced" in path.name.lower():
        return "enhanced"
    return "legacy"


def _existing_dirs(paths) -> list[Path]:
    seen, out = set(), []
    for p in paths:
        try:
            p = Path(p)
        except TypeError:
            continue
        if not p or not str(p).strip():
            continue
        key = str(p).lower()
        if key in seen:
            continue
        seen.add(key)
        if is_game_dir(p):
            out.append(p)
    return out


def _steam_candidates() -> list[Path]:
    """Steam：读注册表拿 SteamPath，再扫 libraryfolders.vdf 里的所有库。"""
    roots: list[Path] = []
    libs: list[Path] = []
    try:
        import winreg  # noqa: PLC0415  (Windows only)
    except ImportError:
        winreg = None

    if winreg is not None:
        try:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, r"Software\Valve\Steam") as k:
                steam_path, _ = winreg.QueryValueEx(k, "SteamPath")
            roots.append(Path(steam_path))
        except OSError:
            pass
        try:
            with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Valve\Steam") as k:
                install, _ = winreg.QueryValueEx(k, "InstallPath")
            roots.append(Path(install))
        except OSError:
            pass

    for root in list(roots):
        vdf = root / "steamapps" / "libraryfolders.vdf"
        if vdf.is_file():
            try:
                text = vdf.read_text(encoding="utf-8", errors="ignore")
                for m in re.finditer(r'"path"\s*"([^"]+)"', text):
                    libs.append(Path(m.group(1).replace("\\\\", "\\")))
            except OSError:
                pass
    libs = roots + libs

    names = ("Grand Theft Auto V", "Grand Theft Auto V Enhanced")
    return [lib / "steamapps" / "common" / n for lib in libs for n in names]


def _epic_candidates() -> list[Path]:
    """Epic：LauncherInstalled.dat 里每个 InstallLocation 都看一眼。"""
    program_data = os.environ.get("ProgramData", r"C:\ProgramData")
    manifest = Path(program_data) / "Epic" / "UnrealEngineLauncher" / "LauncherInstalled.dat"
    out: list[Path] = []
    if not manifest.is_file():
        return out
    try:
        data = json.loads(manifest.read_text(encoding="utf-8", errors="ignore"))
    except (OSError, ValueError):
        return out
    for item in data.get("InstallationList", []):
        app = str(item.get("AppName", "")).lower()
        loc = item.get("InstallLocation")
        if loc and ("gta" in app or "grand" in app):
            out.append(Path(loc))
    return out


def _rockstar_candidates() -> list[Path]:
    """Rockstar Launcher：HKLM\\...\\Rockstar Games\\<title>\\InstallFolder"""
    out: list[Path] = []
    try:
        import winreg
    except ImportError:
        return out
    base = r"SOFTWARE\WOW6432Node\Rockstar Games"
    try:
        with winreg.OpenKey(winreg.HKEY_LOCAL_MACHINE, base) as root_key:
            i = 0
            while True:
                try:
                    sub = winreg.EnumKey(root_key, i)
                except OSError:
                    break
                i += 1
                try:
                    with winreg.OpenKey(root_key, sub) as k:
                        folder, _ = winreg.QueryValueEx(k, "InstallFolder")
                    out.append(Path(folder))
                except OSError:
                    continue
    except OSError:
        pass
    return out


def detect_games() -> list[Path]:
    env_hint = os.environ.get("GTA_DIR")
    guess = [Path(env_hint)] if env_hint else []
    fallback = [
        Path(r"C:\Program Files\Rockstar Games\Grand Theft Auto V"),
        Path(r"C:\Program Files (x86)\Steam\steamapps\common\Grand Theft Auto V"),
        Path(r"D:\SteamLibrary\steamapps\common\Grand Theft Auto V"),
        Path(r"E:\SteamLibrary\steamapps\common\Grand Theft Auto V"),
        Path(r"D:\SteamLibrary\steamapps\common\Grand Theft Auto V Enhanced"),
    ]
    return _existing_dirs(guess + _steam_candidates() + _epic_candidates() + _rockstar_candidates() + fallback)


def resolve_game(args) -> Path | None:
    if getattr(args, "game_dir", None):
        p = Path(args.game_dir)
        if not is_game_dir(p):
            err(f"不是有效的 GTA5 目录（要能同时看到 x64\\data 和 GTA5.exe）：{p}")
            return None
        return p
    found = detect_games()
    if not found:
        err("没找到 GTA5 安装目录，请用 --game-dir 指定，例如：")
        dim(r'  python session_lock.py --game-dir "E:\SteamLibrary\steamapps\common\Grand Theft Auto V" status')
        return None
    if len(found) > 1:
        warn("检测到多个安装，使用第一个（可用 --game-dir 指定）：")
        for i, p in enumerate(found):
            dim(f"    [{i}] {p}  ({edition_of(p)})")
    return found[0]


# --------------------------------------------------------------------------
# 文件读写
# --------------------------------------------------------------------------

def build_meta(key: str, edition: str, top_uid: bool = True) -> bytes:
    # 注意：不写 BOM、不加结尾换行——多一个字节就是另一个指纹。
    text = TEMPLATES[edition].replace("@@KEY@@", key)
    if not top_uid:
        # 增强版有“首行注释导致黑屏/一直重连”的案例，去掉首行是一个已知变体。
        # 变体只影响字节，不影响原理；但同一个战局的人必须用同一个变体。
        decl = '<?xml version="1.0" encoding="UTF-8"?>\n'
        prefix = decl + f"<!--{key}-->\n"
        if text.startswith(prefix):
            text = decl + text[len(prefix):]
    return text.encode("utf-8")


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def read_key(meta: Path) -> str | None:
    try:
        text = meta.read_text(encoding="utf-8", errors="ignore")
    except OSError:
        return None
    m = KEY_IN_META_RE.search(text)
    return m.group(1) if m else None


def detect_variant(data: bytes):
    """识别这份文件是不是我们生成的，返回 (edition, top_uid, key)。"""
    text = data.decode("utf-8", errors="ignore")
    m = KEY_IN_META_RE.search(text)
    if not m:
        return None
    key = m.group(1)
    for edition in TEMPLATES:
        for top_uid in (True, False):
            if build_meta(key, edition, top_uid) == data:
                return edition, top_uid, key
    return None


def is_ours(data: bytes) -> bool:
    """判断这份 startup.meta 是不是本工具（或同结构模板）生成的。

    用来区分“上一次开启留下的文件”和“别家工具/玩家自己的文件”，
    前者不需要备份、关掉时直接删，后者必须先备份再改、关掉时还原。
    """
    return detect_variant(data) is not None


def normalize_password(raw: str) -> str:
    """XML 注释里不能出现 '--'、'<'、'>' 等；顺便限制长度。"""
    return raw.strip()


def validate_key(key: str) -> bool:
    # '--' 出现在 XML 注释内容里是非法的，会把文件结构弄坏
    return bool(KEY_RE.match(key)) and "--" not in key


def random_key() -> str:
    alphabet = string.ascii_lowercase + string.digits
    return "".join(secrets.choice(alphabet) for _ in range(16))


# --------------------------------------------------------------------------
# 子命令
# --------------------------------------------------------------------------

def cmd_status(args) -> int:
    game = resolve_game(args)
    if not game:
        return 2
    meta = meta_path(game)
    edition = args.edition or edition_of(game)

    print(f"游戏目录 : {game}")
    print(f"版本     : {edition}")
    if not meta.is_file():
        print(f"状态     : {paint('未启用（公开战局匹配）', C_WARN)}")
        dim(f"          启用后会写入 {meta}")
        return 0

    data = meta.read_bytes()
    variant = detect_variant(data)
    key = variant[2] if variant else read_key(meta)
    if variant:
        used_edition = variant[0]
        variant_text = "标准（首尾各一处密钥）" if variant[1] else "无首行注释（增强版兼容变体）"
    else:
        used_edition = "未知"
        variant_text = "未知（不是本工具生成的）"
    print(f"状态     : {paint('已启用', C_OK)}")
    print(f"房间密钥 : {key if key else '（未识别）'}")
    print(f"文件版本 : {used_edition} / {variant_text}")
    print(f"文件     : {meta}  ({len(data)} 字节)")
    print(f"SHA-256  : {sha256_bytes(data)}")
    if not variant:
        warn("这份文件不是本工具写的（可能是别家工具或手工改的），disable 时不会动它。")
    if data.endswith(b"\n"):
        warn("文件以换行结尾。只要好友的文件和你逐字节一致就没问题，但不要手工编辑。")
    print()
    dim("把“房间密钥”发给朋友即可；更稳妥的是把文件本身发过去（见 export / verify）。")
    dim("改完必须重启游戏才生效。")
    return 0


def cmd_enable(args) -> int:
    game = resolve_game(args)
    if not game:
        return 2
    edition = args.edition or edition_of(game)

    key = random_key() if args.random else normalize_password(args.password or "")
    if not key:
        err("请用 --password 指定密码，或用 --random 生成一个。")
        return 2
    if not validate_key(key):
        err("密码只允许字母、数字、下划线、点、短横线（1-64 位）。")
        err("原因：它会被原样塞进 XML 注释，出现 '--' 或 '<' '>' 会破坏文件结构。")
        return 2

    meta = meta_path(game)
    bak = backup_path(game)
    meta.parent.mkdir(parents=True, exist_ok=True)

    # 只备份“不是我们写的”原始文件；上一次开启留下的文件直接覆盖，
    # 否则关掉的时候会把工具自己的文件当成“原文件”还原回去。
    if meta.is_file():
        existing = meta.read_bytes()
        if not is_ours(existing) and not bak.is_file():
            shutil.copy2(meta, bak)
            dim(f"已备份原有文件 -> {bak}")

    payload = build_meta(key, edition, top_uid=not args.no_top_uid)
    meta.write_bytes(payload)

    if meta.read_bytes() != payload:
        err("写入校验失败，请检查游戏目录权限。")
        return 1

    ok(f"已写入 {meta}")
    print(f"   版本 : {edition}{'（无首行注释变体）' if args.no_top_uid else ''}")
    print(f"   密钥 : {key}")
    print(f"   指纹 : {sha256_bytes(payload)}")
    print()
    if edition == "enhanced":
        if args.no_top_uid:
            warn("已使用增强版“无首行注释”变体；朋友也必须用同样的变体（直接导出文件给对方最稳）。")
        else:
            warn("增强版若启动黑屏/一直重连，先 disable，再改用 --no-top-uid 重新生成（两边都要换）。")
    warn("请完全退出游戏（含 R* Launcher / Steam 后台进程）后重新启动，改动才会生效。")
    warn("同一战局的所有人必须使用【完全相同】的文件，否则密码一样也碰不到一起。")
    return 0


def cmd_disable(args) -> int:
    game = resolve_game(args)
    if not game:
        return 2
    meta = meta_path(game)
    bak = backup_path(game)

    if bak.is_file():
        shutil.move(str(bak), str(meta))
        ok(f"已恢复原文件：{meta}")
    elif meta.is_file() and is_ours(meta.read_bytes()):
        meta.unlink()
        ok(f"已删除 {meta}")
    elif meta.is_file():
        warn(f"{meta} 不是本工具生成的，没有动它。")
        dim("如果确定要恢复公开战局，请手动删除该文件。")
        return 1
    else:
        dim("本来就没启用，无需操作。")
        return 0
    warn("重启游戏后恢复公开战局匹配。")
    return 0


def cmd_export(args) -> int:
    game = resolve_game(args)
    if not game:
        return 2
    meta = meta_path(game)
    if not meta.is_file():
        err("还没启用，先用 enable 生成文件。")
        return 2
    dest = Path(args.dest)
    if dest.is_dir():
        dest = dest / "startup.meta"
    dest.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(meta, dest)
    ok(f"已导出：{dest}")
    print(f"   SHA-256 : {sha256_bytes(dest.read_bytes())}")
    dim("把这个文件直接发给朋友，放到对方的 x64\\data 下覆盖，比只发密码可靠。")
    return 0


def cmd_verify(args) -> int:
    game = resolve_game(args)
    if not game:
        return 2
    meta = meta_path(game)
    if not meta.is_file():
        err("本机还没启用，先用 enable 生成文件。")
        return 2
    other = Path(args.file)
    if not other.is_file():
        err(f"找不到文件：{other}")
        return 2

    mine, theirs = meta.read_bytes(), other.read_bytes()
    h1, h2 = sha256_bytes(mine), sha256_bytes(theirs)
    print(f"本机 : {h1}")
    print(f"对方 : {h2}")
    if h1 == h2:
        ok("逐字节一致 —— 只要版本/大区相同，你们会被匹配进同一个战局。")
        return 0

    err("不一致 —— 指纹不同，永远碰不到一起。")
    if abs(len(mine) - len(theirs)) == 1 and (mine.endswith(b"\n") != theirs.endswith(b"\n")):
        print("  只差一个换行：几乎可以确定是末尾多了/少了一个 \\n。")
    for i, (a, b) in enumerate(zip(mine, theirs)):
        if a != b:
            print(f"  第一个差异在偏移 {i}：{mine[max(0,i-20):i+20]!r} != {theirs[max(0,i-20):i+20]!r}")
            break
    dim("直接让对方用 export 出来的文件覆盖，比手工改密码稳。")
    return 1


# --------------------------------------------------------------------------

def main(argv=None) -> int:
    parser = argparse.ArgumentParser(
        prog="session_lock.py",
        description="GTA Online 战局锁（startup.meta 方案）参考实现",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例:\n"
               "  python session_lock.py status\n"
               "  python session_lock.py enable --random\n"
               "  python session_lock.py enable --password my-room-2026\n"
               "  python session_lock.py export D:/share/startup.meta\n"
               "  python session_lock.py verify D:/share/startup.meta\n"
               "  python session_lock.py disable\n",
    )
    parser.add_argument("--game-dir", help="GTA5 安装根目录；不填则自动检测 Steam/Epic/R* 安装")
    parser.add_argument("--edition", choices=sorted(TEMPLATES), help="强制指定版本模板")
    sub = parser.add_subparsers(dest="cmd", required=True)

    sub.add_parser("status", help="查看当前是否启用、密钥和文件指纹").set_defaults(func=cmd_status)

    p_enable = sub.add_parser("enable", help="写入 startup.meta，开启密码战局")
    group = p_enable.add_mutually_exclusive_group()
    group.add_argument("--password", help="房间密码（字母数字 _ . -）")
    group.add_argument("--random", action="store_true", help="随机生成一个密码，等价于单人战局")
    p_enable.add_argument(
        "--no-top-uid",
        action="store_true",
        help="去掉首行密钥注释（增强版黑屏/重连时的已知变体，所有人必须一致）",
    )
    p_enable.set_defaults(func=cmd_enable)

    sub.add_parser("disable", help="恢复公开战局匹配").set_defaults(func=cmd_disable)

    p_export = sub.add_parser("export", help="导出当前 startup.meta，发给朋友")
    p_export.add_argument("dest", help="导出路径（目录或文件名）")
    p_export.set_defaults(func=cmd_export)

    p_verify = sub.add_parser("verify", help="校验对方文件与本机是否逐字节一致")
    p_verify.add_argument("file", help="对方的 startup.meta")
    p_verify.set_defaults(func=cmd_verify)

    args = parser.parse_args(argv)
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
