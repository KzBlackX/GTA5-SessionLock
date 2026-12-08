# GTA5 战局锁 / PlayKit「加密战局」逆向笔记

> **只想要成品**：下载 [`dist/GTA5-SessionLock.exe`](dist/GTA5-SessionLock.exe)
> （Windows x64，单文件、无运行库依赖），双击按菜单操作。
> 组队时房主「导出 startup.meta」、朋友「导入」，都重启游戏即可。
> 打 `v*` tag 时 GitHub Actions 会自动构建并发布 Release。

> 结论先说：**它不是加密，也不是防火墙/代理锁房，而是往游戏目录里塞一个
> `x64\data\startup.meta`，用「密码」改变本机的游戏内容指纹。**
> R* 的匹配服务按内容指纹分池：指纹一样的人才会被放进同一个战局，
> 指纹不一样的人连邀请都进不来。删掉文件就回到公开战局。

截图里那个弹窗（雷神加速器内嵌、标注「本工具由第三方 [Playkit] 提供」）的
三个要素，正好一一对应这件事：

| 界面元素 | 实际做的事 |
| --- | --- |
| `游戏路径` + `选择` | 找到 `GTA5.exe` 所在根目录，确认 `x64\data` 存在 |
| `房间密码` / `随机密码` / `复制` | 一个字符串，会被原样写进 `startup.meta` |
| 「开启/解除加密后，请重启游戏让改动生效」 | 该文件只在**游戏启动时**被读取，指纹在启动时算好 |
| `保存并开启加密` / `解除加密` | 写文件 / 删文件（或还原备份） |

一个网络层的锁房工具不需要知道游戏装在哪、也不需要重启游戏。这两点基本就
把实现方式钉死了。

---

## 1. 文件长什么样

路径：`<GTA5 安装目录>\x64\data\startup.meta`（Legacy 和 Enhanced 都是这个路径）

内容是一份 `CDataFileMgr__ContentsOfDataFileXml`，密码放在 XML 注释里，
**首尾各一处**（社区流传的文件两处都叫 `YourUniqueID`）：

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!--my-room-2026-->
<CDataFileMgr__ContentsOfDataFileXml>
	<disabledFiles />
	<includedXmlFiles itemType="CDataFileMgr__DataFileArray" />
	<includedDataFiles />
	<dataFiles itemType="CDataFileMgr__DataFile">
	  <Item>
	   <filename>platform:/data/cdimages/scaleform_platform_pc.rpf</filename>
	   <fileType>RPF_FILE</fileType>
	  </Item>
	  <Item>
	   <filename>platform:/data/cdimages/scaleform_frontend.rpf</filename>
	   <fileType>RPF_FILE_PRE_INSTALL</fileType>
	  </Item>
	 </dataFiles>
	<contentChangeSets itemType="CDataFileMgr__ContentChangeSet" />
	<dataFiles itemType="CDataFileMgr__DataFile" />
	<patchFiles />
</CDataFileMgr__ContentsOfDataFileXml>
<!--my-room-2026-->
```

几个要点：

* 这个文件**原版游戏里没有**，是纯新增的松散文件；游戏的数据文件管理器会读取
  它，把它当成"启动时要加载的数据文件清单"的一部分。
* 密码只是注释，XML 解析层面等于没写；它起作用的唯一方式是**改变文件的原始字节**。
* 所以文件必须**逐字节一致**：多一个末尾换行、少一个空格、tab 换成空格，
  都会得到另一个指纹。社区教程里反复强调"注意文件末尾是否有多余的换行符"
  就是这个原因。
* 密码里不能出现 `--`（XML 注释的结束符），否则文件结构坏掉。

## 2. 为什么这样就能锁房

GTA Online 是「R* 匹配服务 + 玩家间 P2P」。客户端在登录/建房时会带上自己的
**内容指纹（对安装目录里数据文件做的哈希）**：

* 匹配服务端按指纹分池 → 搜索公开战局时，只会返回指纹相同的战局；
* 加入握手时对方/服务端还会再校验一次 → 所以**直接邀请也进不去**，
  提示通常是"无法加入战局"之类。

于是：

| 你做的事 | 结果 |
| --- | --- |
| 密码独一无二（随机） | 全世界没有第二个人有这份文件 → 你永远一个人 → **单人战局** |
| 和朋友用同一个密码 + 同一份文件 | 指纹相同 → 匹配进同一个战局 → **密码战局** |
| 删掉 / 改名 `startup.meta` | 指纹回到官方值 → 回到公开战局 |
| 密码不同 | 指纹不同 → 永远碰不到，哪怕好友列表里互相能看见 |

注意"朋友"不等于游戏内好友：能不能进只取决于文件，跟好友关系无关。
反过来说，任何拿到这份文件的人（包括外挂玩家）都能进来——它不是权限系统。

## 3. PlayKit 客户端大概长这样

界面是 Web（雷神客户端内嵌页面），干活的是本地的一个 helper 进程/服务：

1. **定位安装目录**：Steam 读 `HKCU\Software\Valve\Steam\SteamPath` +
   `steamapps\libraryfolders.vdf` 里的所有库；Epic 读
   `%ProgramData%\Epic\UnrealEngineLauncher\LauncherInstalled.dat`；
   R* 读 `HKLM\SOFTWARE\WOW6432Node\Rockstar Games\<title>\InstallFolder`。
   这就是"选择"按钮背后干的事。
2. **写文件**：用内置模板替换密码，写成 UTF-8 无 BOM、无末尾换行；
   写之前把已存在的 `startup.meta` 备份成 `.bak`，写之后回读校验。
3. **状态**：`复制` 把密码塞剪贴板；`解除加密` 还原备份或删除文件；
   检测到游戏在跑就提示重启（文件在启动时才会被读）。
4. **版本模板**：Legacy 和 Enhanced 的 meta schema 不一样——Enhanced 的
   `<Item>` 多了 `registerAs / locked / loadCompletely / ...` 字段，还有
   `scaleform_frontend_gen9.rpf`。用错模板轻则无效，重则启动黑屏/报错
   （社区里确实有 Enhanced 因为首行注释导致进不去、删掉首行才好的案例）。
5. **互通性坑**：指纹是整份文件的哈希，所以**同一个战局的人必须用同一个
   工具版本/同一份模板**。工具升级模板后，老版本和新版本的用户即使密码
   一样也进不去同一个战局。正经做法是提供"导出文件"，让朋友直接覆盖。

## 4. 风险

* **不是加密**：密码以明文躺在文件里，谁拿到文件谁就能进；也别用它传敏感信息。
* **改游戏目录 = 改游戏文件**：属于 EULA 灰区。这个文件不注入进程、不改内存，
  社区长期使用没见到大规模封号，但风险不为零；Enhanced 有 BattlEye，更谨慎些。
* **平台更新会让模板失效**：尤其 Enhanced，R* 一改 schema 就得跟着改。
* 战局里只要有人知道密码/拿到文件，外挂照样能进来——它挡的是"随机匹配到的路人"。

---

## 5. 本仓库的参考实现

`session_lock.py`，一个标准库实现的 CLI，把上面每一步都摊开写了：

```bash
python session_lock.py status                    # 看当前状态、密钥、文件指纹
python session_lock.py enable --random           # 单人战局（随机密钥）
python session_lock.py enable --password my-room-2026
python session_lock.py enable --password my-room-2026 --no-top-uid   # 增强版黑屏时用
python session_lock.py export D:/share/startup.meta   # 导出文件发给朋友（推荐）
python session_lock.py verify D:/share/startup.meta   # 校验两边是否逐字节一致
python session_lock.py disable                   # 还原/删除，回到公开战局
```

* 自动检测 Steam / Epic / R* 安装，也可 `--game-dir "E:\SteamLibrary\steamapps\common\Grand Theft Auto V"`。
* `--edition enhanced` 可强制用 Enhanced 模板（默认按 `GTA5_Enhanced.exe` / 目录名判断）。
* `--no-top-uid` 去掉首行密钥注释——增强版"黑屏 / 一直重连"的已知变体；同一战局的人必须用同一个变体。
* 只备份"不是本工具写的"原文件；`disable` 会还原它。别家工具写的文件不会被误删。
* `verify` 会指出第一个差异字节，最常见的"差一个换行"会直接点出来。

### 5.1 打包版（Windows 单文件 exe）

`dist/GTA5-SessionLock.exe` 是 Go 静态编译的 x64 控制台程序，**单文件、无运行库依赖**，
双击就是中文菜单：开启 / 随机密钥 / 导出 / 导入 / 校验 / 解除 / 换目录。

* 源码在 [`go/main.go`](go/main.go)，Python 版在 [`session_lock.py`](session_lock.py)；
* 使用说明（给朋友看的那份）：[`dist/使用说明.txt`](dist/使用说明.txt)；
* 导出的文件与 Python 版**逐字节相同**（同一密钥的 SHA-256 一致），两版可以混用；
* CI：[`.github/workflows/build.yml`](.github/workflows/build.yml)，push 构建、打 tag 发 Release。

## 6. FAQ：增强版和传承版都能用吗？

**都能，但不是同一份文件。**

| | 传承版 Legacy | 增强版 Enhanced |
| --- | --- | --- |
| 路径 | `x64\data\startup.meta` | 同左 |
| 模板 | 老 schema（`<Item>` 只有 `filename`/`fileType`） | 新 schema（`<Item>` 多了 `registerAs`、`locked`、`loadCompletely`…，多 `scaleform_frontend_gen9.rpf`、`script.rpf`、`<allowedFolders />`） |
| 稳定性 | 很稳，社区用了几年 | 更挑版本：有"首行注释导致启动黑屏/一直重连"的案例，删掉首行才进得去 |
| 反作弊 | 2024-09-17 起也有 BattlEye | 自带 BattlEye |

判断自己装的哪个：目录里有 `GTA5_Enhanced.exe` 就是增强版，只有 `GTA5.exe` 是传承版
（`session_lock.py` 会自动判断，也可以 `--edition` 强制指定）。

三个必须一致的东西，缺一不可：

1. **游戏版本**（传承版和增强版是两个游戏，战局不互通）；
2. **文件本身的字节**（同模板、同变体、同密码）；
3. **大区/平台**（Steam / Epic / R* 之间能否互通取决于游戏本身，与这个方法无关）。

所以最省事的做法永远是：**一个人生成，`export` 出文件，其他人直接覆盖**，
不要各自手工改密码。

## 7. 锁房之后：任务、邀请、加入会怎样？

一句话：**不影响"能不能玩"，只影响"和谁玩"。**

### 7.1 多人任务（抢劫 / 联系人 / CEO·摩托帮 / 竞速）

* 你们几个用的是同一份文件 → 本来就在同一个战局里 → 发起、邀请、进任务大厅都正常。
* 任务大厅是**独立实例**，进去以后跟战局无关；做完选"留在当前战局"会回到你们自己的战局。
* **随机匹配会明显变差**：你被隔离在"只有持有这份文件的人"的池子里，快速加入差事 /
  随机组队基本匹不到路人。这不是坏了，是同一套过滤规则的副作用。
* 想临时打随机：`disable` → 重启游戏 → 打完再 `enable`（两边都要，否则回不到同一个战局）。

### 7.2 邀请 / 加入战局

| 场景 | 结果 |
| --- | --- |
| 同文件好友邀请你 | ✅ 正常 |
| 你邀请同文件好友 | ✅ 正常 |
| 好友列表"加入游戏"（同文件） | ✅ 正常 |
| 没文件 / 密码不同的人（含好友） | ❌ 握手被拒：无法加入战局 / 资产不同 |
| 你主动邀请没文件的人 | ❌ 一样进不来（拦在加入握手，不在邀请按钮） |
| 你去加别人的公共战局 | ❌ 进不去，除非你也删掉文件 |

* 所以"安全边界"是**文件**，不是好友关系：临时来玩的朋友也得放同一份文件。
* 掉线重连会回到同一个池子，反而更容易重新汇合。
* 公开战局该有的东西（商战、随机事件、公开出货）都还在，只是人只有你们。

### 7.3 BattlEye

* 传承版 **2024-09-17** 的 1.69 更新就集成了 BattlEye，不是只有增强版有。
* `startup.meta` 是**纯数据文件**：不注入进程、不改内存、不加载驱动、不 hook，
  不在 BE 的主要检测面上；社区从 BE 上线前后一直这么用，没有因此大规模封号的报告。
* 但它是"往游戏目录加文件"，仍属 EULA 灰区；**别和其他 mod / 菜单混用**——那才是 BE 真正会抓的。
* 风险不为零：R\* 若某天把安装目录纳入文件白名单校验，这招会直接失效（而不是封号）。

> 免责声明：仅供学习研究。修改游戏目录请自行承担 EULA / 封号风险，
> 与 Rockstar Games、Take-Two、雷神、PlayKit 均无关。

## 8. 参考

* 开源同款实现：<https://github.com/hugsyf/RSLobbyManager>（Python，写 `x64\data\startup.meta`）
* 社区流传的模板文件：<https://github.com/Raitou/GTA-V-Public-Solo-Friend-Session>
* 教程（含密码改法、末尾换行注意事项）：<https://82lf.cn/179.html>
* Legacy / Enhanced 两套模板与 BattlEye 相关说明：<https://github.com/WerIstLuka/GTAOnlineLinux/blob/main/manual.md>
