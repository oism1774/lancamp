"""Проверка установщика на настоящей Windows: окна, файлы, реестр, процессы.

Запускает GitHub Actions. S3 и набор игры подменные, остальное как у людей.
"""
import base64, ctypes, hashlib, http.server, io, json, os, re, shutil, subprocess, sys, threading, time, winreg, zipfile
from ctypes import wintypes
from email.utils import formatdate
from pathlib import Path
from PIL import ImageGrab
from playwright.sync_api import sync_playwright

ROOT = Path(__file__).resolve().parents[2]
SHOTS = ROOT / "test/windows/shots"; SHOTS.mkdir(exist_ok=True)
WORK = Path(os.environ["RUNNER_TEMP"]) / "lancamp"; shutil.rmtree(WORK, ignore_errors=True); WORK.mkdir()
LOCAL = Path(os.environ["LOCALAPPDATA"]) / "LANCamp"
DOWNLOADS = WORK / "Downloads"; DOWNLOADS.mkdir()
SETUP = DOWNLOADS / "LANCamp-Setup.exe"
D = Path(r"D:\Games\LANCamp") if Path("D:\\").exists() else WORK / "Games/LANCamp"
C = Path(r"C:\Camp folder\LANCamp")
UNINSTALL = r"Software\Microsoft\Windows\CurrentVersion\Uninstall\LANCamp"
LINK = Path(os.environ["APPDATA"]) / r"Microsoft\Windows\Start Menu\Programs\LANCamp.lnk"
user32 = ctypes.windll.user32
user32.FindWindowW.restype = wintypes.HWND
def shoot(name):
    """Снимок экрана: файлом и строкой в журнал, чтобы посмотреть без скачивания."""
    try: im = ImageGrab.grab().convert("RGB")
    except OSError as e: print("снимок не вышел:", e); return
    im.save(SHOTS / f"{name}.png"); im.thumbnail((1100, 1100)); f = io.BytesIO(); im.save(f, "JPEG", quality=70)
    print(f"SHOT {name} {base64.b64encode(f.getvalue()).decode()}", flush=True)


md5 = lambda b: hashlib.md5(b).hexdigest()


def build(version, out, code=None, stamp=None):
    flags = f"-H=windowsgui -X main.filesURL=http://127.0.0.1:9099 -X main.version={version} -X main.built={stamp or int(time.time())}"
    subprocess.run(["go", "build", "-trimpath", "-ldflags", flags, "-o", str(out), "."], cwd=code or ROOT / "app", check=True, env={**os.environ, "CGO_ENABLED": "0"})
    return out.read_bytes()


http.server.ThreadingHTTPServer.handle_error = lambda *a: None  # окно закрылось посреди запроса - это нормально
store = {}  # имя -> (байты, время)


class S3(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def do_HEAD(self): self.do_GET()
    def do_GET(self):
        data, when = store.get(self.path[1:], (None, 0))
        if data is None:
            self.send_response(403); self.send_header("Content-Length", "0"); self.end_headers(); return
        part = re.match(r"bytes=(\d+)-", self.headers.get("Range", "")); start = int(part[1]) if part else 0
        self.send_response(206 if start else 200)
        self.send_header("ETag", f'"{md5(data)}"'); self.send_header("Last-Modified", formatdate(when, usegmt=True))
        self.send_header("Content-Length", str(len(data) - start))
        if start: self.send_header("Content-Range", f"bytes {start}-{len(data) - 1}/{len(data)}")
        self.end_headers()
        if self.command == "GET": self.wfile.write(data[start:])


def wait(what, f, limit=60):
    end = time.time() + limit
    while time.time() < end:
        try:
            got = f()
        except (OSError, FileNotFoundError):
            got = None
        if got: return got
        time.sleep(0.3)
    shoot("failed")
    print(subprocess.run(["powershell", "-NoProfile", "-Command", "Get-CimInstance Win32_Process -Filter \"name like '%edge%'\" | select -First 1 ProcessId,CommandLine | fl | Out-String -Width 1500"], capture_output=True, text=True).stdout[:4000])
    raise SystemExit(f"НЕ ДОЖДАЛСЯ: {what}. Процессы: {running()}")


def ok(cond, what):
    if not cond:
        shoot("failed"); raise SystemExit(f"ОШИБКА: {what}")
    print("  ok:", what, flush=True)


def running():
    out = subprocess.run(["powershell", "-NoProfile", "-Command", "Get-Process | ? {$_.Name -like 'LANCamp*'} | % {$_.Path}"], capture_output=True, text=True).stdout
    return [x.strip().lower() for x in out.splitlines() if x.strip()]


def reg(key, name=""):
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, key) as k: return winreg.QueryValueEx(k, name)[0]
    except FileNotFoundError: return None


# Отладочный порт страницы внутри окна. Переменную среды движок под администратором не
# слушает, поэтому через политику в реестре этой временной машины.
PORT = {"LANCamp.exe": 9222, "LANCamp-Setup.exe": 9223}
for root in (winreg.HKEY_LOCAL_MACHINE, winreg.HKEY_CURRENT_USER):
    with winreg.CreateKeyEx(root, r"Software\Policies\Microsoft\Edge\WebView2\AdditionalBrowserArguments", 0, winreg.KEY_SET_VALUE | winreg.KEY_WOW64_64KEY) as k:
        for name, port in PORT.items(): winreg.SetValueEx(k, name, 0, winreg.REG_SZ, f"--remote-debugging-port={port}")
start = lambda exe, *args: subprocess.Popen([str(exe), *args], cwd=str(WORK))


class Page:
    """Страница внутри окна LANCamp."""
    def __init__(self, p, selector, exe="LANCamp.exe"):
        def connect():
            try:
                self.b = p.chromium.connect_over_cdp(f"http://127.0.0.1:{PORT[exe]}", timeout=3000)
                self.g = self.b.contexts[0].pages[0]; self.g.wait_for_selector(selector, timeout=3000); return True
            except Exception as e:
                self.why = str(e)[:200]; return False
        try: wait(f"окно с {selector}", connect, 90)
        except SystemExit: print(self.why); raise
        self.g.set_default_timeout(20000)
    def shot(self, name):
        time.sleep(0.6); shoot(f"{name}")
    def close(self):
        try: self.g.evaluate("window.lcWindow('close')")
        except Exception: pass


def closed(): wait("все окна закрылись", lambda: not running(), 30); time.sleep(1)


def main(p):
    now = int(time.time())
    a = build("9.0.0", WORK / "a.exe", stamp=now - 3600)
    b = build("9.0.1", WORK / "b.exe", stamp=now - 60)
    (WORK / "fake").mkdir(); (WORK / "fake/main.go").write_text("package main\nfunc main(){}\n"); (WORK / "fake/go.mod").write_text("module fake\ngo 1.24\n")
    subprocess.run(["go", "build", "-o", str(WORK / "launcher.exe"), "."], cwd=WORK / "fake", check=True)
    z = io.BytesIO()
    with zipfile.ZipFile(z, "w", zipfile.ZIP_DEFLATED) as f:
        f.write(WORK / "launcher.exe", "LANCamp/freesmlauncher.exe")
        f.writestr("LANCamp/instances/LANCamp/instance.cfg", "[General]\nname=LANCamp\n")
        f.writestr("LANCamp/freesmlauncher.cfg", "[General]\n")
        f.writestr("LANCamp/big.bin", os.urandom(20 << 20))
    store["LANCamp.zip"] = (z.getvalue(), now - 7200); store["LANCamp-Setup.exe"] = (a, now - 3500)
    threading.Thread(target=http.server.ThreadingHTTPServer(("127.0.0.1", 9099), S3).serve_forever, daemon=True).start()
    SETUP.write_bytes(a)

    print("1. Чистая установка в выбранную папку", flush=True)
    start(SETUP); g = Page(p, "#wgo:enabled", "LANCamp-Setup.exe"); g.shot("1-setup")
    ok(g.g.input_value("#where").lower() == str(LOCAL).lower(), "предлагает AppData")
    g.g.fill("#where", r"C:\Windows\System32\config"); g.g.wait_for_timeout(1000); print("   ", g.g.inner_text("#wnote"))

    print("   окно выбора папки", flush=True)
    g.g.fill("#where", str(D.parent)); g.g.wait_for_timeout(1000)
    g.g.evaluate("document.getElementById('wpick').click()")
    h = wait("окно выбора папки", lambda: user32.FindWindowW(None, "Куда поставить LANCamp?"), 20); time.sleep(1.5); g.shot("2-folder")
    user32.PostMessageW(h, 0x111, 2, 0) # Отмена
    g.g.wait_for_selector("#wpick:enabled"); g.g.wait_for_selector("#wgo:enabled")
    ok(g.g.input_value("#where") == str(D), "отмена оставляет папку: " + g.g.input_value("#where"))
    WORK.joinpath("Pick").mkdir()
    g.g.fill("#where", str(WORK / "Pick")); g.g.wait_for_timeout(1000); g.g.evaluate("document.getElementById('wpick').click()")
    h = wait("окно выбора папки", lambda: user32.FindWindowW(None, "Куда поставить LANCamp?"), 20); time.sleep(1.5)
    user32.PostMessageW(h, 0x111, 1, 0) # Выбор папки
    g.g.wait_for_selector("#wpick:enabled"); g.g.wait_for_timeout(500)
    ok(g.g.input_value("#where").lower() == str(WORK / "Pick" / "LANCamp").lower(), "выбранная папка попала в поле: " + g.g.input_value("#where"))

    g.g.fill("#where", str(D)); g.g.wait_for_selector("#wgo:enabled"); g.shot("3-ready"); g.g.click("#wgo")
    exe = lambda d: str(d / "LANCamp.exe").lower()
    wait("LANCamp запустился из своей папки, установщик закрылся", lambda: running() == [exe(D)])
    g = Page(p, "#gate section[data-screen=signin]:not([hidden])"); g.shot("4-installed")
    ok((D / "kit/freesmlauncher.exe").exists(), "набор на месте")
    ok(reg(UNINSTALL, "InstallLocation") == str(D), "запись в Installed apps")
    ok(reg(r"Software\Classes\lancamp\shell\open\command") == f'"{D}\\LANCamp.exe" "%1"', "ссылки lancamp://")
    ok(LINK.exists(), "ярлык в Start")
    ok(not LOCAL.exists(), "в AppData ничего не осталось")

    print("2. LANCamp открыт - установщик просит закрыть", flush=True)
    (D / "kit/instances/LANCamp/saves/World").mkdir(parents=True); (D / "kit/instances/LANCamp/saves/World/level.dat").write_text("my world")
    (D / "kit/freesmlauncher.cfg").write_text(f"[General]\nJavaDir={D.as_posix()}/kit/java\n")
    start(SETUP); sg = Page(p, "#wgo:enabled", "LANCamp-Setup.exe").g
    ok(sg.input_value("#where") == str(D), "установщик нашёл, где стоит LANCamp")
    ok(sg.inner_text("#wgo") == "ОБНОВИТЬ", "предлагает обновить"); sg.click("#wgo"); sg.wait_for_selector("#etext:visible")
    ok("Закрой его окно" in sg.inner_text("#etext"), "сказал закрыть LANCamp"); time.sleep(.5); shoot("5-open")
    g.close(); wait("окно LANCamp закрылось", lambda: running() == [str(SETUP).lower()]); time.sleep(2)

    print("3. Переезд на другой диск", flush=True)
    sg.click("[data-do=retry]"); sg.wait_for_selector("#wgo:enabled"); sg.fill("#where", str(C.parent)); sg.wait_for_timeout(1200)
    ok(sg.inner_text("#wgo") == "ПЕРЕНЕСТИ", "предлагает перенести: " + sg.inner_text("#wnote")); shoot("6-move")
    sg.click("#wgo"); wait("LANCamp запустился с нового места", lambda: running() == [exe(C)]); time.sleep(3)
    ok((C / "kit/instances/LANCamp/saves/World/level.dat").read_text() == "my world", "мир переехал")
    ok(C.as_posix() in (C / "kit/freesmlauncher.cfg").read_text(), "путь внутри настроек лаунчера исправлен")
    ok(not D.exists(), "старая папка убрана"); ok(reg(UNINSTALL, "InstallLocation") == str(C), "Windows знает новое место")
    os.system("taskkill /im LANCamp.exe /f >nul"); closed()

    print("4. Вышла новая версия, а установщик в Downloads старый", flush=True)
    store["LANCamp-Setup.exe"] = (b, now)
    start(SETUP); g = Page(p, "#wgo:enabled", "LANCamp-Setup.exe"); g.g.click("#wgo")
    wait("LANCamp обновился и запустился", lambda: running() == [exe(C)]); ok(md5((C / "LANCamp.exe").read_bytes()) == md5(b), "поставилась новая версия, а не старая из Downloads")
    os.system("taskkill /im LANCamp.exe /f >nul"); closed()

    print("5. Программа обновляет себя сама", flush=True)
    (C / "LANCamp.exe").write_bytes(a); st = json.loads((C / "state.json").read_text()); st["appETag"] = ""; (C / "state.json").write_text(json.dumps(st))
    start(C / "LANCamp.exe"); wait("обновилась", lambda: md5((C / "LANCamp.exe").read_bytes()) == md5(b)); wait("и снова открылась", lambda: running() == [exe(C)])
    g = Page(p, "#gate section[data-screen=signin]:not([hidden])"); g.shot("7-updated")

    print("   прячется к часам и возвращается", flush=True)
    main_, tray = user32.FindWindowW(None, "LANCamp"), user32.FindWindowW("LANCampTray", None)
    ok(tray and user32.IsWindowVisible(main_), "окно на экране")
    hide = lambda: user32.SendMessageW(wintypes.HWND(tray), 0x8003, 0, 0)
    ok(hide() == 1 and not user32.IsWindowVisible(main_), "спряталось, значок есть"); g.shot("9-tray")
    user32.PostMessageW(wintypes.HWND(tray), 0x8001, 1, wintypes.LPARAM(0x202)); wait("щелчок по значку вернул окно", lambda: user32.IsWindowVisible(main_), 10)
    hide(); start(C / "LANCamp.exe"); wait("второй запуск вернул то же окно", lambda: user32.IsWindowVisible(main_), 20); time.sleep(2)
    ok(running() == [exe(C)], "LANCamp по-прежнему один"); g.shot("9-back"); g.close(); closed()

    print("6. Удаление", flush=True)
    start(C / "LANCamp.exe", "--uninstall")
    for i in range(2):
        h = wait("вопрос Windows", lambda: user32.FindWindowW("#32770", "LANCamp"), 20); time.sleep(1); shoot(f"8-remove{i}")
        user32.PostMessageW(h, 0x111, 6, 0) if i == 0 else user32.PostMessageW(h, 0x10, 0, 0); time.sleep(2) # Да, потом закрываем сообщение
    wait("папка удалена", lambda: not C.exists(), 30); ok(C.parent.exists(), "соседнее не тронуто")
    ok(reg(UNINSTALL, "InstallLocation") is None and not LINK.exists(), "ярлык и записи убраны")

    print("7. Старая установка в AppData после обновления остаётся программой, а не установщиком", flush=True)
    LOCAL.mkdir(); (LOCAL / "LANCamp.exe").write_bytes(b)
    with zipfile.ZipFile(io.BytesIO(z.getvalue())) as f: f.extractall(WORK / "x")
    shutil.move(str(WORK / "x/LANCamp"), str(LOCAL / "kit")); (LOCAL / "state.json").write_text(json.dumps({"kitETag": f'"{md5(z.getvalue())}"', "appETag": "", "files": {}}))
    start(LOCAL / "LANCamp.exe"); g = Page(p, "#gate section[data-screen=signin]:not([hidden])"); ok(reg(UNINSTALL, "InstallLocation") == str(LOCAL), "место записано"); g.close(); closed()
    print("ВСЁ РАБОТАЕТ")


with sync_playwright() as p:
    try: main(p)
    finally:
        try: shoot("last")
        except OSError: pass
        os.system("taskkill /im LANCamp-Setup.exe /f >nul 2>&1 & taskkill /im LANCamp.exe /f >nul 2>&1")
