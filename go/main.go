package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	appName      = "GTA5 战局锁"
	appVersion   = "1.0"
	backupSuffix = ".sessionlock.bak"
)

// ---------------------------------------------------------------------------
// 模板：@@KEY@@ 是“密码”唯一出现的地方，其余字节必须固定。
// 指纹按整份文件字节算，所以模板一改，所有人的文件都得跟着换。
// ---------------------------------------------------------------------------

var legacyTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!--@@KEY@@-->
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
</CDataFileMgr__ContentsOfDataFileXml>@SP21@
<!--@@KEY@@-->`

var enhancedTemplate = `<?xml version="1.0" encoding="UTF-8"?>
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
<!--@@KEY@@-->`

var templates = map[string]string{
	"legacy":   legacyTemplate,
	"enhanced": enhancedTemplate,
}

var (
	keyRe       = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	keyInMetaRe = regexp.MustCompile(`<!--([A-Za-z0-9_.\-]{1,64})-->`)
	regValueRe  = regexp.MustCompile(`(?mi)^\s+(\S+)\s+REG_\w+\s+(.+?)\s*$`)
	vdfPathRe   = regexp.MustCompile(`"path"\s+"([^"]+)"`)
)

func init() {
	var sb strings.Builder
	sb.WriteString(legacyTemplate)
	legacyTemplate = strings.Replace(sb.String(), "@SP21@", strings.Repeat(" ", 21), 1)
	templates["legacy"] = legacyTemplate
}

// ---------------------------------------------------------------------------
// 基础工具
// ---------------------------------------------------------------------------

func metaPath(dir string) string {
	return filepath.Join(dir, "x64", "data", "startup.meta")
}

func backupPath(dir string) string {
	return filepath.Join(dir, "x64", "data", "startup.meta"+backupSuffix)
}

func exists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isGameDir(dir string) bool {
	if dir == "" || !isDir(filepath.Join(dir, "x64", "data")) {
		return false
	}
	for _, exe := range []string{"GTA5.exe", "GTA5_Enhanced.exe", "PlayGTAV.exe", "GTAVLauncher.exe", "Launcher.exe"} {
		if exists(filepath.Join(dir, exe)) {
			return true
		}
	}
	return false
}

func editionOf(dir string) string {
	if exists(filepath.Join(dir, "GTA5_Enhanced.exe")) || strings.Contains(strings.ToLower(filepath.Base(dir)), "enhanced") {
		return "enhanced"
	}
	return "legacy"
}

func editionName(e string) string {
	if e == "enhanced" {
		return "增强版 Enhanced"
	}
	return "传承版 Legacy"
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func validKey(k string) bool {
	return keyRe.MatchString(k) && !strings.Contains(k, "--")
}

func randomKey() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	b := make([]byte, 16)
	for i := range b {
		b[i] = alphabet[int(raw[i])%len(alphabet)]
	}
	return string(b)
}

func buildMeta(key, edition string, topUID bool) []byte {
	tpl, ok := templates[edition]
	if !ok {
		tpl = templates["legacy"]
	}
	text := strings.ReplaceAll(tpl, "@@KEY@@", key)
	if !topUID {
		const decl = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
		prefix := decl + "<!--" + key + "-->\n"
		if strings.HasPrefix(text, prefix) {
			text = decl + text[len(prefix):]
		}
	}
	return []byte(text)
}

type variantInfo struct {
	edition string
	topUID  bool
	key     string
}

func detectVariant(data []byte) (*variantInfo, bool) {
	m := keyInMetaRe.FindSubmatch(data)
	if m == nil {
		return nil, false
	}
	key := string(m[1])
	for _, ed := range []string{"legacy", "enhanced"} {
		for _, top := range []bool{true, false} {
			if string(buildMeta(key, ed, top)) == string(data) {
				return &variantInfo{edition: ed, topUID: top, key: key}, true
			}
		}
	}
	return nil, false
}

func readKey(data []byte) string {
	if m := keyInMetaRe.FindSubmatch(data); m != nil {
		return string(m[1])
	}
	return ""
}

func gameRunning() string {
	for _, name := range []string{"GTA5.exe", "GTA5_Enhanced.exe"} {
		out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+name, "/NH").Output()
		if err == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(name)) {
			return name
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// 游戏目录探测
// ---------------------------------------------------------------------------

func regQuery(args ...string) []string {
	out, err := exec.Command("reg", append([]string{"query"}, args...)...).Output()
	if err != nil {
		return nil
	}
	var vals []string
	for _, m := range regValueRe.FindAllStringSubmatch(string(out), -1) {
		vals = append(vals, m[2])
	}
	return vals
}

func steamRoots() []string {
	var roots []string
	roots = append(roots, regQuery(`HKCU\Software\Valve\Steam`, "/v", "SteamPath")...)
	roots = append(roots, regQuery(`HKLM\SOFTWARE\WOW6432Node\Valve\Steam`, "/v", "InstallPath")...)
	return roots
}

func steamCandidates() []string {
	var out []string
	for _, root := range steamRoots() {
		libs := []string{root}
		vdf := filepath.Join(root, "steamapps", "libraryfolders.vdf")
		if b, err := os.ReadFile(vdf); err == nil {
			for _, m := range vdfPathRe.FindAllStringSubmatch(string(b), -1) {
				libs = append(libs, strings.ReplaceAll(m[1], `\\`, `\`))
			}
		}
		for _, lib := range libs {
			for _, name := range []string{"Grand Theft Auto V", "Grand Theft Auto V Enhanced"} {
				out = append(out, filepath.Join(lib, "steamapps", "common", name))
			}
		}
	}
	return out
}

type launcherInstalled struct {
	InstallationList []struct {
		AppName         string `json:"AppName"`
		InstallLocation string `json:"InstallLocation"`
	} `json:"InstallationList"`
}

func epicCandidates() []string {
	var out []string
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	manifest := filepath.Join(programData, "Epic", "UnrealEngineLauncher", "LauncherInstalled.dat")
	b, err := os.ReadFile(manifest)
	if err != nil {
		return out
	}
	var li launcherInstalled
	if json.Unmarshal(b, &li) != nil {
		return out
	}
	for _, item := range li.InstallationList {
		app := strings.ToLower(item.AppName)
		if strings.Contains(app, "gta") || strings.Contains(app, "grand") {
			out = append(out, item.InstallLocation)
		}
	}
	return out
}

func rockstarCandidates() []string {
	return regQuery(`HKLM\SOFTWARE\WOW6432Node\Rockstar Games`, "/s", "/v", "InstallFolder")
}

func fallbackCandidates() []string {
	var out []string
	for _, drive := range []string{"C:", "D:", "E:", "F:", "G:"} {
		out = append(out,
			drive+`\SteamLibrary\steamapps\common\Grand Theft Auto V`,
			drive+`\SteamLibrary\steamapps\common\Grand Theft Auto V Enhanced`,
			drive+`\Program Files\Rockstar Games\Grand Theft Auto V`,
			drive+`\Program Files (x86)\Steam\steamapps\common\Grand Theft Auto V`,
		)
	}
	return out
}

func detectGames() []string {
	var all []string
	all = append(all, os.Getenv("GTA_DIR"))
	all = append(all, steamCandidates()...)
	all = append(all, epicCandidates()...)
	all = append(all, rockstarCandidates()...)
	all = append(all, fallbackCandidates()...)

	seen := map[string]bool{}
	var out []string
	for _, p := range all {
		if p == "" {
			continue
		}
		p = filepath.Clean(strings.TrimSpace(p))
		k := strings.ToLower(p)
		if seen[k] || !isGameDir(p) {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

// cleanPath 处理拖拽/粘贴进来的路径：去引号、去尾部分隔符、支持指到 x64/data。
func cleanPath(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "\"'")
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, `\/`)
	if s == "" {
		return ""
	}
	if isGameDir(s) {
		return filepath.Clean(s)
	}
	if isDir(s) {
		base := strings.ToLower(filepath.Base(s))
		if base == "data" {
			s = filepath.Dir(s)
			base = strings.ToLower(filepath.Base(s))
		}
		if base == "x64" {
			s = filepath.Dir(s)
		}
		if isGameDir(s) {
			return filepath.Clean(s)
		}
		for _, name := range []string{"Grand Theft Auto V", "Grand Theft Auto V Enhanced"} {
			c := filepath.Join(s, name)
			if isGameDir(c) {
				return c
			}
		}
	}
	return ""
}

// cleanFileArg 处理文件路径参数（只去引号/空白，不要求是游戏目录）。
func cleanFileArg(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "\"'")
	return strings.TrimSpace(s)
}

// ---------------------------------------------------------------------------
// 动作
// ---------------------------------------------------------------------------

type session struct {
	dir     string
	edition string
}

func (s session) metaFile() string   { return metaPath(s.dir) }
func (s session) backupFile() string { return backupPath(s.dir) }

func (s session) statusLines() []string {
	lines := []string{
		fmt.Sprintf("游戏目录 : %s", s.dir),
		fmt.Sprintf("版本     : %s", editionName(s.edition)),
	}
	if !exists(s.metaFile()) {
		lines = append(lines, "状态     : 未开启（公开战局匹配）")
		return lines
	}
	data, err := os.ReadFile(s.metaFile())
	if err != nil {
		lines = append(lines, "状态     : 读取失败："+err.Error())
		return lines
	}
	if v, ok := detectVariant(data); ok {
		variantText := "标准（首尾各一处密钥）"
		if !v.topUID {
			variantText = "无首行注释变体"
		}
		lines = append(lines,
			"状态     : 已开启",
			fmt.Sprintf("房间密钥 : %s", v.key),
			fmt.Sprintf("文件版本 : %s / %s", editionName(v.edition), variantText),
		)
	} else {
		lines = append(lines,
			"状态     : 已开启（文件不是本工具生成的，disable 不会动它）",
			fmt.Sprintf("房间密钥 : %s", readKey(data)),
		)
	}
	lines = append(lines,
		fmt.Sprintf("文件     : %s", s.metaFile()),
		fmt.Sprintf("大小     : %d 字节", len(data)),
		fmt.Sprintf("指纹     : %s", sha256Hex(data)),
	)
	return lines
}

func (s session) enable(key string, topUID bool) (string, error) {
	if !validKey(key) {
		return "", fmt.Errorf("密钥只允许字母、数字、下划线、点、短横线（1-64 位），且不能包含 --（会破坏 XML 注释）")
	}
	if err := os.MkdirAll(filepath.Dir(s.metaFile()), 0o755); err != nil {
		return "", err
	}

	var notes []string
	if exists(s.metaFile()) {
		old, err := os.ReadFile(s.metaFile())
		if err == nil {
			if _, ours := detectVariant(old); !ours && !exists(s.backupFile()) {
				if err := os.WriteFile(s.backupFile(), old, 0o644); err != nil {
					return "", fmt.Errorf("备份原文件失败：%w", err)
				}
				notes = append(notes, "已备份原有文件 -> "+s.backupFile())
			}
		}
	}

	payload := buildMeta(key, s.edition, topUID)
	if err := os.WriteFile(s.metaFile(), payload, 0o644); err != nil {
		return "", fmt.Errorf("写入失败（游戏装在 Program Files 下时需要管理员权限）：%w", err)
	}
	check, err := os.ReadFile(s.metaFile())
	if err != nil || string(check) != string(payload) {
		return "", fmt.Errorf("写入校验失败，请检查游戏目录权限/杀毒软件")
	}
	_ = os.Remove(s.markerFile())

	notes = append(notes,
		"已写入 "+s.metaFile(),
		fmt.Sprintf("版本     : %s%s", editionName(s.edition), map[bool]string{true: "（无首行注释变体）", false: ""}[!topUID]),
		"房间密钥 : "+key,
		"指纹     : "+sha256Hex(payload),
	)
	if running := gameRunning(); running != "" {
		notes = append(notes, "注意："+running+" 正在运行，请完全退出后重新启动游戏。")
	} else {
		notes = append(notes, "请启动游戏，改动在游戏启动时生效。")
	}
	return strings.Join(notes, "\n"), nil
}

func (s session) markerFile() string { return s.metaFile() + ".imported" }

// importFile 用朋友发来的文件覆盖本机，保证两边逐字节一致。
func (s session) importFile(src string) (string, error) {
	if !exists(src) {
		return "", fmt.Errorf("找不到文件：%s", src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	if !bytes.Contains(data, []byte("CDataFileMgr__ContentsOfDataFileXml")) {
		return "", fmt.Errorf("这不像 startup.meta（内容里没有 CDataFileMgr 标记）")
	}
	if err := os.MkdirAll(filepath.Dir(s.metaFile()), 0o755); err != nil {
		return "", err
	}
	if exists(s.metaFile()) && !exists(s.backupFile()) {
		old, _ := os.ReadFile(s.metaFile())
		if _, ours := detectVariant(old); !ours {
			if err := os.WriteFile(s.backupFile(), old, 0o644); err != nil {
				return "", err
			}
		}
	}
	if err := os.WriteFile(s.metaFile(), data, 0o644); err != nil {
		return "", fmt.Errorf("写入失败（游戏装在 Program Files 下时需要管理员权限）：%w", err)
	}
	check, err := os.ReadFile(s.metaFile())
	if err != nil || string(check) != string(data) {
		return "", fmt.Errorf("写入校验失败，请检查权限/杀毒软件")
	}
	if err := os.WriteFile(s.markerFile(), []byte(sha256Hex(data)), 0o644); err != nil {
		return "", err
	}
	key := readKey(data)
	if key == "" {
		key = "（未识别）"
	}
	return fmt.Sprintf("已导入：%s\n房间密钥 : %s\n指纹     : %s\n请完全退出游戏后重新启动。", s.metaFile(), key, sha256Hex(data)), nil
}

func (s session) disable() (string, error) {
	if exists(s.backupFile()) {
		if err := os.Rename(s.backupFile(), s.metaFile()); err != nil {
			return "", err
		}
		_ = os.Remove(s.markerFile())
		return "已恢复原文件：" + s.metaFile(), nil
	}
	if exists(s.metaFile()) {
		data, _ := os.ReadFile(s.metaFile())
		_, ours := detectVariant(data)
		if !ours && !exists(s.markerFile()) {
			return "", fmt.Errorf("%s 不是本工具生成的，没有动它。确需恢复请手动删除", s.metaFile())
		}
		if err := os.Remove(s.metaFile()); err != nil {
			return "", err
		}
		_ = os.Remove(s.markerFile())
		return "已删除 " + s.metaFile(), nil
	}
	return "本来就没开启，无需操作。", nil
}

func (s session) export(dest string) (string, error) {
	if !exists(s.metaFile()) {
		return "", fmt.Errorf("还没开启，先开启再导出")
	}
	if dest == "" {
		dest = filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
		if !isDir(dest) {
			if exe, err := os.Executable(); err == nil {
				dest = filepath.Dir(exe)
			}
		}
		dest = filepath.Join(dest, "startup.meta")
	}
	if isDir(dest) {
		dest = filepath.Join(dest, "startup.meta")
	}
	data, err := os.ReadFile(s.metaFile())
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return "", err
	}
	return "已导出：" + dest + "\n指纹     : " + sha256Hex(data) +
		"\n把这个文件直接发给朋友，覆盖到对方的 x64\\data 下即可。", nil
}

func (s session) verify(other string) (string, bool, error) {
	if !exists(s.metaFile()) {
		return "", false, fmt.Errorf("本机还没开启")
	}
	mine, err := os.ReadFile(s.metaFile())
	if err != nil {
		return "", false, err
	}
	theirs, err := os.ReadFile(other)
	if err != nil {
		return "", false, fmt.Errorf("读不到文件：%w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "本机 : %s\n对方 : %s\n", sha256Hex(mine), sha256Hex(theirs))
	if string(mine) == string(theirs) {
		b.WriteString("结果 : 逐字节一致 —— 会被匹配到同一个战局")
		return b.String(), true, nil
	}
	b.WriteString("结果 : 不一致 —— 永远碰不到一起\n")
	if len(mine) != len(theirs) && abs(len(mine)-len(theirs)) == 1 {
		b.WriteString("       只差一个字节，多半是末尾多/少了一个换行\n")
	}
	n := len(mine)
	if len(theirs) < n {
		n = len(theirs)
	}
	for i := 0; i < n; i++ {
		if mine[i] != theirs[i] {
			fmt.Fprintf(&b, "       第一个差异在偏移 %d\n", i)
			break
		}
	}
	b.WriteString("       让对方直接覆盖你导出的文件，比手改密码稳")
	return b.String(), false, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// ---------------------------------------------------------------------------
// 交互界面
// ---------------------------------------------------------------------------

var stdin = bufio.NewReader(os.Stdin)

func ask(label string) string {
	fmt.Print(label)
	line, _ := stdin.ReadString('\n')
	return strings.TrimSpace(line)
}

func pause() {
	fmt.Print("\n按回车返回菜单...")
	_, _ = stdin.ReadString('\n')
}

func printHeader() {
	fmt.Println("==================================================")
	fmt.Printf("  %s v%s\n", appName, appVersion)
	fmt.Println("  公开战局里只有你们几个：靠 startup.meta 指纹隔离")
	fmt.Println("==================================================")
}

func chooseGame(preferred string) (session, bool) {
	if d := cleanPath(preferred); d != "" {
		return session{dir: d, edition: editionOf(d)}, true
	}
	dirs := detectGames()
	switch len(dirs) {
	case 0:
		fmt.Println("\n没自动找到 GTA5 安装目录。")
		fmt.Println("可以把游戏文件夹（含 GTA5.exe 的那一层）直接拖进这个窗口，或手动输入路径：")
	case 1:
		return session{dir: dirs[0], edition: editionOf(dirs[0])}, true
	default:
		fmt.Println("\n检测到多个安装：")
		for i, d := range dirs {
			fmt.Printf("  [%d] %s  (%s)\n", i+1, d, editionName(editionOf(d)))
		}
		fmt.Println("  [0] 手动输入")
		choice := ask("请选择: ")
		var idx int
		if _, err := fmt.Sscanf(choice, "%d", &idx); err == nil && idx >= 1 && idx <= len(dirs) {
			d := dirs[idx-1]
			return session{dir: d, edition: editionOf(d)}, true
		}
	}

	for {
		raw := ask("游戏目录: ")
		if d := cleanPath(raw); d != "" {
			return session{dir: d, edition: editionOf(d)}, true
		}
		if raw == "" {
			return session{}, false
		}
		fmt.Println("这个路径不对：需要能找到 x64\\data 和 GTA5.exe")
	}
}

func runMenu(s session) {
	for {
		fmt.Println()
		printHeader()
		for _, line := range s.statusLines() {
			fmt.Println("  " + line)
		}
		fmt.Println("--------------------------------------------------")
		fmt.Println("  1. 开启（输入房间密码）")
		fmt.Println("  2. 开启（随机密钥 = 单人战局）")
		fmt.Println("  3. 导出文件给朋友")
		fmt.Println("  4. 导入朋友发来的文件")
		fmt.Println("  5. 校验朋友的文件")
		fmt.Println("  6. 解除（恢复公开战局）")
		fmt.Println("  7. 更换游戏目录")
		fmt.Println("  0. 退出")
		fmt.Println("--------------------------------------------------")

		switch ask("请选择: ") {
		case "1":
			key := ask("房间密码（字母数字 _ . -，朋友必须完全一致）: ")
			msg, err := s.enable(key, true)
			fmt.Println()
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
			}
			pause()
		case "2":
			key := randomKey()
			fmt.Println()
			fmt.Println("随机密钥：" + key)
			msg, err := s.enable(key, true)
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
			}
			pause()
		case "3":
			fmt.Println("\n直接回车 = 导出到桌面（startup.meta）")
			dest := ask("导出路径: ")
			msg, err := s.export(dest)
			fmt.Println()
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
			}
			pause()
		case "4":
			fmt.Println("\n把朋友发来的 startup.meta 拖进窗口，或输入路径")
			src := cleanFileArg(ask("文件路径: "))
			msg, err := s.importFile(src)
			fmt.Println()
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
			}
			pause()
		case "5":
			fmt.Println("\n把朋友发来的 startup.meta 拖进窗口，或输入路径")
			other := cleanFileArg(ask("对方文件: "))
			msg, _, err := s.verify(other)
			fmt.Println()
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
			}
			pause()
		case "6":
			msg, err := s.disable()
			fmt.Println()
			if err != nil {
				fmt.Println("[失败]", err)
			} else {
				fmt.Println(msg)
				fmt.Println("重启游戏后恢复公开战局匹配。")
			}
			pause()
		case "7":
			if ns, ok := chooseGame(""); ok {
				s = ns
			}
		case "0", "q", "Q":
			return
		default:
			fmt.Println("没这个选项。")
		}
	}
}

// ---------------------------------------------------------------------------
// 入口
// ---------------------------------------------------------------------------

func main() {
	var (
		optDir     string
		optEnable  bool
		optPass    string
		optRandom  bool
		optNoTop   bool
		optEdition string
		optDisable bool
		optStatus  bool
		optExport  string
		optVerify  string
		optImport  string
	)
	flag.StringVar(&optDir, "dir", "", "游戏目录（GTA5.exe 所在层）")
	flag.StringVar(&optDir, "game-dir", "", "同 -dir")
	flag.BoolVar(&optEnable, "enable", false, "开启战局锁")
	flag.StringVar(&optPass, "password", "", "房间密码（配合 -enable）")
	flag.BoolVar(&optRandom, "random", false, "随机密钥（配合 -enable）")
	flag.BoolVar(&optNoTop, "no-top-uid", false, "去掉首行注释（增强版黑屏时的变体）")
	flag.StringVar(&optEdition, "edition", "", "legacy / enhanced，默认自动判断")
	flag.BoolVar(&optDisable, "disable", false, "解除战局锁")
	flag.BoolVar(&optStatus, "status", false, "查看状态")
	flag.StringVar(&optExport, "export", "", "导出 startup.meta 到指定路径")
	flag.StringVar(&optVerify, "verify", "", "校验对方 startup.meta")
	flag.StringVar(&optImport, "import", "", "导入朋友发来的 startup.meta")
	flag.Parse()

	cliMode := optEnable || optDisable || optStatus || optExport != "" || optVerify != "" || optImport != "" || optPass != "" || optRandom

	if !cliMode && flag.NArg() == 0 {
		s, ok := chooseGame(optDir)
		if !ok {
			fmt.Println("已退出。")
			return
		}
		runMenu(s)
		fmt.Println("\n已退出，按回车关闭窗口...")
		_, _ = stdin.ReadString('\n')
		return
	}

	var s session
	dir := cleanPath(optDir)
	if dir == "" {
		if dirs := detectGames(); len(dirs) > 0 {
			dir = dirs[0]
		}
	}
	if dir == "" {
		fmt.Fprintln(os.Stderr, "没找到 GTA5 目录，请用 -dir 指定")
		os.Exit(2)
	}
	s = session{dir: dir, edition: editionOf(dir)}
	if optEdition != "" {
		s.edition = optEdition
	}

	switch {
	case optStatus:
		for _, line := range s.statusLines() {
			fmt.Println(line)
		}
	case optEnable:
		key := optPass
		if optRandom || key == "" {
			key = randomKey()
			fmt.Println("随机密钥：" + key)
		}
		msg, err := s.enable(key, !optNoTop)
		if err != nil {
			fmt.Fprintln(os.Stderr, "[失败]", err)
			os.Exit(1)
		}
		fmt.Println(msg)
	case optDisable:
		msg, err := s.disable()
		if err != nil {
			fmt.Fprintln(os.Stderr, "[失败]", err)
			os.Exit(1)
		}
		fmt.Println(msg)
	case optExport != "":
		msg, err := s.export(cleanFileArg(optExport))
		if err != nil {
			fmt.Fprintln(os.Stderr, "[失败]", err)
			os.Exit(1)
		}
		fmt.Println(msg)
	case optImport != "":
		msg, err := s.importFile(cleanFileArg(optImport))
		if err != nil {
			fmt.Fprintln(os.Stderr, "[失败]", err)
			os.Exit(1)
		}
		fmt.Println(msg)
	case optVerify != "":
		msg, same, err := s.verify(cleanFileArg(optVerify))
		if err != nil {
			fmt.Fprintln(os.Stderr, "[失败]", err)
			os.Exit(1)
		}
		fmt.Println(msg)
		if !same {
			os.Exit(1)
		}
	}
}
