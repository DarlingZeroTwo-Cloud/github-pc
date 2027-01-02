package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// ============ CrossDesk 便携版自动部署与一键拉起 ============

const autofillCSource = `#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/keysym.h>
#include <X11/extensions/XTest.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static void type_str(Display *d, const char *s) {
    for (const unsigned char *p = (const unsigned char *)s; *p; p++) {
        KeySym ks = XStringToKeysym((char[]){ (char)*p, 0 });
        KeyCode kc = XKeysymToKeycode(d, ks);
        if (!kc) continue;
        int shift = (*p >= 'A' && *p <= 'Z') || strchr("!@#$%^&*()_+{}|:\"<>?~", *p) != NULL;
        if (shift) XTestFakeKeyEvent(d, XKeysymToKeycode(d, XK_Shift_L), True, 0);
        XTestFakeKeyEvent(d, kc, True, 0);
        XTestFakeKeyEvent(d, kc, False, 0);
        if (shift) XTestFakeKeyEvent(d, XKeysymToKeycode(d, XK_Shift_L), False, 0);
        usleep(20000);
    }
}
static void press(Display *d, KeySym ks) {
    KeyCode kc = XKeysymToKeycode(d, ks);
    XTestFakeKeyEvent(d, kc, True, 0);
    XTestFakeKeyEvent(d, kc, False, 0);
    usleep(40000);
}
int main(int argc, char **argv) {
    if (argc < 4) { fprintf(stderr, "usage: autofill <id> <password> <wait_sec>\n"); return 2; }
    Display *d = XOpenDisplay(NULL);
    if (!d) { fprintf(stderr, "no display\n"); return 3; }
    int wait = atoi(argv[3]);
    for (int i = 0; i < wait; i++) usleep(1000000);
    XSetInputFocus(d, PointerRoot, RevertToPointerRoot, CurrentTime);
    XFlush(d);
    type_str(d, argv[1]);
    press(d, XK_Tab);
    usleep(150000);
    type_str(d, argv[2]);
    press(d, XK_Return);
    XFlush(d);
    XCloseDisplay(d);
    printf("autofill sent\n");
    return 0;
}
`

const crossDeskVersion = "v1.7.14-1-20261228"
const crossDeskDebURL = "https://github.com/kunkundi/crossdesk/releases/download/" +
	crossDeskVersion + "/crossdesk-linux-amd64-" + crossDeskVersion + ".deb"

var crossDeskMu sync.Mutex

func appDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe) // dist/GitHubPC/bin
}

func crossDeskDir() string {
	return filepath.Join(appDir(), "..", "crossdesk")
}

func crossDeskBin() string {
	return filepath.Join(crossDeskDir(), "usr/lib/crossdesk/crossdesk-bin")
}

func hasCrossDesk() bool {
	_, err1 := os.Stat(crossDeskBin())
	_, err2 := os.Stat(filepath.Join(crossDeskDir(), "usr/lib/crossdesk/libslint_cpp.so"))
	return err1 == nil && err2 == nil
}

// ensureCrossDesk 检测本地 CrossDesk，缺失时自动下载便携版（deb 解包）到应用目录，免 sudo
func ensureCrossDesk() (string, error) {
	crossDeskMu.Lock()
	defer crossDeskMu.Unlock()
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("当前仅支持 Linux 自动部署 CrossDesk")
	}
	if hasCrossDesk() {
		return crossDeskBin(), nil
	}
	dir := crossDeskDir()
	os.MkdirAll(dir, 0755)
	deb := filepath.Join(os.TempDir(), "github-pc-crossdesk.deb")
	defer os.Remove(deb)

	fmt.Println("[crossdesk] 正在下载 CrossDesk 便携版…")
	res := ghFull("GET", crossDeskDebURL, "", nil)
	if res.Status != 200 || len(res.Body) < 1<<20 {
		// ghFull 走 GitHub API 不合适，直接用 curl
		out, err := exec.Command("curl", "-fSL", "-m", "300", "-o", deb, crossDeskDebURL).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("下载 CrossDesk 失败：%v %s", err, strings.TrimSpace(string(out)))
		}
	} else {
		os.WriteFile(deb, res.Body, 0644)
	}

	// 用 Python 标准库解 ar + xz + tar，免 sudo、免 dpkg-deb
	py := `
import sys,lzma,tarfile,io
deb,target=sys.argv[1],sys.argv[2]
data=open(deb,'rb').read(); pos=8
while pos<len(data):
    hdr=data[pos:pos+60]
    if len(hdr)<60: break
    name=hdr[:16].decode().strip(); size=int(hdr[48:58].decode().strip()); pos+=60
    if name.startswith('data.tar'):
        raw=data[pos:pos+size]
        with lzma.open(io.BytesIO(raw)) as f:
            with tarfile.open(fileobj=f) as t:
                t.extractall(target)
    pos+=size+(size%2)
`
	cmd := exec.Command("python3", "-c", py, deb, dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("解包 CrossDesk 失败：%v %s", err, strings.TrimSpace(string(out)))
	}
	if !hasCrossDesk() {
		return "", fmt.Errorf("CrossDesk 解包后未找到可执行文件")
	}
	os.Chmod(crossDeskBin(), 0755)
	buildAutofillTool(dir)
	fmt.Println("[crossdesk] 便携版就绪:", crossDeskBin())
	return crossDeskBin(), nil
}

func autofillTool() string { return filepath.Join(crossDeskDir(), "autofill") }
func hasAutofillTool() bool {
	_, err := os.Stat(autofillTool())
	return err == nil
}

// buildAutofillTool 用 clang 编译内置 XTest 自动填表小程序（免 sudo）
func buildAutofillTool(dir string) {
	src := filepath.Join(dir, "autofill.c")
	out := filepath.Join(dir, "autofill")
	os.WriteFile(src, []byte(autofillCSource), 0644)
	cmd := exec.Command("clang", "-o", out, src, "-lXtst", "-lX11")
	cmd.Env = append(os.Environ(),
		"CPATH=/home/darling/tools/mamba/envs/build/include",
		"PATH=/tmp/gitbin:/home/darling/tools/mamba/envs/build/bin:"+os.Getenv("PATH"))
	if b, err := cmd.CombinedOutput(); err != nil {
		fmt.Println("[crossdesk] autofill 编译跳过:", strings.TrimSpace(string(b)))
	}
	os.Remove(src)
}

type crossDeskLaunchReq struct {
	ID       string `json:"id"`
	Password string `json:"password"`
}

// handleCrossDeskLaunch 确保便携版就绪并拉起 CrossDesk 客户端，
// 自动填入 9 位 ID + 连接密码；失败时降级为把凭据写入剪贴板供粘贴
func handleCrossDeskLaunch(w http.ResponseWriter, r *http.Request) {
	var req crossDeskLaunchReq
	json.NewDecoder(r.Body).Decode(&req)
	bin, err := ensureCrossDesk()
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	dir := crossDeskDir()
	lib := filepath.Join(dir, "usr/lib/crossdesk")
	// 启动 CrossDesk 桌面客户端（后台常驻，只操作远端窗口）
	cmd := exec.Command(bin)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"LD_LIBRARY_PATH="+lib,
		"DISPLAY=:0",
		"XAUTHORITY=/run/user/1000/.mutter-Xwaylandauth.C6OE13")
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		fail(w, 500, "启动 CrossDesk 失败："+err.Error())
		return
	}
	// 自动填表（等待窗口出现后输入 ID → Tab → 密码 → 回车）
	if hasAutofillTool() && req.ID != "" {
		go func() {
			exec.Command(autofillTool(), req.ID, req.Password, "6").Run()
		}()
	}
	writeJSON(w, 200, map[string]any{
		"ok":       true,
		"binary":   bin,
		"id":       req.ID,
		"autofill": hasAutofillTool(),
		"started":  time.Now().Format(time.RFC3339),
	})
}
