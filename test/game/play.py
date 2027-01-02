#!/usr/bin/env python3
"""Запускает настоящий Minecraft с модами лагеря: сначала все сразу, потом каждый шейдер.

play.py mods.json папка [lancamp-client.jar] - mods.json это ответ lancamp-link (/mods).
С jar проверяется и меню лагеря. Переменная QUICK=1: только меню, без остальных модов.
Нужны Java, Xvfb (DISPLAY), xdotool и ImageMagick. В сеть игра не входит: мир одиночный.
"""
import base64, concurrent.futures as cf, hashlib, json, os, shutil, subprocess, sys, time, urllib.parse, urllib.request

LIST, HOME = json.load(open(sys.argv[1])), os.path.abspath(sys.argv[2])
GAME, W, H = HOME + "/game", 854, 480


def get(url, to=None, sha1=None):
    if to and os.path.exists(to):
        return to
    for n in range(4):
        try:
            req = urllib.request.Request(urllib.parse.quote(url, safe=":/%+?=&"), headers={"User-Agent": "oism1774/LANCamp test"})
            data = urllib.request.urlopen(req, timeout=60).read()
            break
        except OSError:
            if n == 3:
                raise
            time.sleep(2 + n * 3)
    if sha1 and hashlib.sha1(data).hexdigest() != sha1:
        sys.exit("bad checksum: " + url)
    if not to:
        return json.loads(data)
    os.makedirs(os.path.dirname(to), exist_ok=True)
    open(to, "wb").write(data)
    return to


def fits(rules):
    ok = not rules
    for r in rules or []:
        if "features" not in r and r.get("os", {}).get("name", "linux") == "linux" and "arch" not in r.get("os", {}):
            ok = r["action"] == "allow"
    return ok


def install():
    game = LIST["game"]
    versions = get("https://piston-meta.mojang.com/mc/game/version_manifest_v2.json")["versions"]
    v = get(next(x["url"] for x in versions if x["id"] == game))
    fabric = get(f"https://meta.fabricmc.net/v2/versions/loader/{game}/{LIST['fabric']}/profile/json")
    jobs, libs = [], {}
    for lib in v["libraries"]:
        if fits(lib.get("rules")) and "artifact" in lib.get("downloads", {}):
            a = lib["downloads"]["artifact"]
            g, n, _, *c = lib["name"].split(":")
            libs[(g, n, *c)] = f"{HOME}/libraries/{a['path']}"
            jobs.append((a["url"], f"{HOME}/libraries/{a['path']}", a["sha1"]))
    for lib in fabric["libraries"]:
        g, n, ver, *c = lib["name"].split(":")
        path = f"{g.replace('.', '/')}/{n}/{ver}/{'-'.join([n, ver, *c])}.jar"
        libs[(g, n, *c)] = f"{HOME}/libraries/{path}"
        jobs.append((lib.get("url", "https://maven.fabricmc.net/") + path, f"{HOME}/libraries/{path}", None))
    jar = f"{HOME}/client.jar"
    jobs.append((v["downloads"]["client"]["url"], jar, v["downloads"]["client"]["sha1"]))
    index = get(v["assetIndex"]["url"], f"{HOME}/assets/indexes/{v['assetIndex']['id']}.json")
    for o in json.load(open(index))["objects"].values():
        h = o["hash"]
        jobs.append((f"https://resources.download.minecraft.net/{h[:2]}/{h}", f"{HOME}/assets/objects/{h[:2]}/{h}", h))
    for m in LIST["mods"]:
        for f in m["files"]:
            jobs.append((f["url"], f"{GAME}/{f['dir']}/{f['name']}", None))
    with cf.ThreadPoolExecutor(24) as pool:
        list(pool.map(lambda j: get(*j), {j[1]: j for j in jobs}.values()))
    for m in LIST["mods"]:
        for f in m["files"]:
            if hashlib.sha512(open(f"{GAME}/{f['dir']}/{f['name']}", "rb").read()).hexdigest() != f["sha512"]:
                sys.exit("bad checksum: " + f["name"])
    return ["java", "-Xmx3G", "--enable-native-access=ALL-UNNAMED", "-cp", ":".join([*libs.values(), jar]), fabric["mainClass"],
            "--username", "tester", "--uuid", "0" * 32, "--accessToken", "0", "--version", game, "--gameDir", GAME, "--assetsDir", HOME + "/assets",
            "--assetIndex", v["assetIndex"]["id"], "--width", str(W), "--height", str(H)]


def shot(name):
    subprocess.run(["import", "-window", "root", "-crop", f"{W}x{H}+0+0", "+repage", "-quality", "80", f"{HOME}/{name}.jpg"], check=False)
    try:
        print("SHOT", name, base64.b64encode(open(f"{HOME}/{name}.jpg", "rb").read()).decode(), flush=True)
    except OSError:
        pass


def only(map_):
    """Миникарта в игре одна: остальные отодвигаем в соседнюю папку."""
    maps = {m["slug"]: m["files"] for m in LIST["mods"] if m.get("group") == "map" and m["slug"] != "xaeros-world-map"}
    keep = {f["name"] for m in LIST["mods"] if m["slug"] not in maps or m["slug"] == map_ for f in m["files"]}
    os.makedirs(HOME + "/off", exist_ok=True)
    for f in [f for files in maps.values() for f in files]:
        on, off = f"{GAME}/{f['dir']}/{f['name']}", f"{HOME}/off/{f['name']}"
        here, there = (off, on) if f["name"] in keep else (on, off)
        if os.path.exists(here):
            os.rename(here, there)
    return list(maps)


def why(log):
    """Строки, по которым видно виновника: само исключение, причины и имена модов."""
    lines = open(log, errors="replace").read().splitlines()
    at = next((i for i, x in enumerate(lines) if "Crash Report ----" in x or "Incompatible mods" in x or "Mixin apply" in x and "failed" in x), None)
    if at is None:
        return lines[-60:]
    return [x for x in lines[max(0, at - 5):at + 140] if x.strip()][:110]


def play(command, name, shader="", create=False):
    """Возвращает, что пошло не так. Пустая строка - всё хорошо."""
    os.makedirs(GAME + "/config", exist_ok=True)
    open(GAME + "/config/iris.properties", "w").write(f"enableShaders={'true' if shader else 'false'}\nshaderPack={shader}\n")
    log = f"{HOME}/{name}.log"
    args = command + ([] if create else ["--quickPlaySingleplayer", os.listdir(GAME + "/saves")[0]])
    game = subprocess.Popen(args, cwd=GAME, stdout=open(log, "w"), stderr=subprocess.STDOUT)

    def wait(words, limit):
        end = time.time() + limit
        while time.time() < end:
            text = open(log, errors="replace").read()
            if any(w in text for w in words):
                return ""
            if "Failed to create backend OpenGL" in text:
                return "no graphics on this computer"
            if game.poll() is not None:
                return f"the game closed with code {game.returncode}"
            time.sleep(1)
        return f"waited {limit} s for {words[0]}"

    def click(x, y):
        subprocess.run(["xdotool", "mousemove", str(x), str(y), "sleep", "0.3", "click", "1"], check=False)

    try:
        bad = ""
        if create:
            bad = wait(["Sound engine started", "Created: 1024x"], 240)
            time.sleep(0 if bad else 25)
            shot(name + "-menu")
        if create and not bad:
            click(W // 2, 236)  # «Одиночная игра»
            time.sleep(6)
            shot(name + "-create")
            click(W // 2 - 158, H - 34)  # «Создать новый мир»
        bad = bad or wait(["joined the game", "logged in with entity id"], 420)
        if not bad:
            time.sleep(75 if shader else 45)  # программная отрисовка медленная
            if game.poll() is not None:
                bad = f"the game closed with code {game.returncode}"
        shot(name)
        if not bad and not shader:
            subprocess.run(["xdotool", "key", "e"], check=False)
            time.sleep(8)
            shot(name + "-inventory")
        text = open(log, errors="replace").read()
        for line in text.splitlines():
            if any(w in line for w in ("Failed to create shader rendering pipeline", "Disabling shaders", "Failed to load the shaderpack", "Crash report", "ShaderCompileException")):
                bad = bad or line.strip()[:300]
        return bad
    finally:
        game.terminate()
        try:
            game.wait(60)
        except subprocess.TimeoutExpired:
            game.kill()


def menus(command):
    """Меню лагеря: Esc, настройки, выход из мира, потеря связи, закрытие игры. Координаты для масштаба 2."""
    json.dump({"server": "127.0.0.1:1", "world": "Выживание"}, open(GAME + "/config/lancamp.json", "w"))
    log = HOME + "/menus.log"
    game = subprocess.Popen(command + ["--quickPlaySingleplayer", os.listdir(GAME + "/saves")[0]], cwd=GAME, stdout=open(log, "w"), stderr=subprocess.STDOUT)
    end = time.time() + 300
    while "logged in with entity id" not in open(log, errors="replace").read():
        if game.poll() is not None or time.time() > end:
            shot("menus-failed")
            return "the world did not open"
        time.sleep(1)
    time.sleep(25)

    def step(name, *keys, pause=6):
        subprocess.run(["xdotool", *keys], check=False)
        time.sleep(pause)
        shot("menu-" + name)

    def click(x, y):
        return "mousemove", str(x), str(y), "sleep", "0.3", "click", "1"

    step("1-pause", "key", "Escape")
    step("2-settings", *click(324, 212))
    step("3-back", "key", "Escape")
    step("4-more", *click(532, 212))
    subprocess.run(["xdotool", "key", "Escape"], check=False)
    time.sleep(3)
    subprocess.run(["xdotool", "key", "Escape"], check=False)
    time.sleep(3)
    step("5-camp", *click(324, 276), pause=15)
    step("6-lost", *click(426, 236), pause=12)
    subprocess.run(["xdotool", *click(426, 356)], check=False)
    try:
        code = game.wait(40)
    except subprocess.TimeoutExpired:
        shot("menu-7-stuck")
        game.kill()
        return "the game did not close from the menu"
    text = open(log, errors="replace").read()
    for line in text.splitlines():
        if "[LANCamp]" in line or "lancamp" in line and ("ERROR" in line or "Mixin apply" in line):
            return line[:300]
    return f"closed with code {code}" if code else ""


if os.environ.get("QUICK"):
    LIST["mods"] = []
command = install()
if len(sys.argv) > 3:
    os.makedirs(GAME + "/mods", exist_ok=True)
    shutil.copy(sys.argv[3], GAME + "/mods/")
os.makedirs(GAME, exist_ok=True)
open(GAME + "/options.txt", "w").write(os.environ.get("OPTIONS", ""))
shaders = [(m["slug"], f["name"]) for m in LIST["mods"] if m["kind"] == "shader" for f in m["files"] if f["dir"] == "shaderpacks"]
maps = only("xaeros-minimap")
bad = {"all-mods": play(command, "all-mods", create=True)}
if not bad["all-mods"] and len(sys.argv) > 3:
    bad["menus"] = menus(command)
    os.remove(GAME + "/config/lancamp.json")
if not bad["all-mods"]:
    for slug, file in shaders:
        bad[slug] = play(command, slug, shader=file)
    for slug in maps[1:]:
        only(slug)
        os.rename(GAME + "/saves", f"{HOME}/off/saves-{slug}")  # мир помнит, с какой миникартой создан
        bad[slug] = play(command, slug, create=True)
print("options after:", [x for x in open(GAME + "/options.txt").read().split("\n") if x.split(":")[0] in ("lang", "renderDistance", "guiScale", "tutorialStep", "soundCategory_music", "onboardAccessibility", "version")])
for name, wrong in bad.items():
    print("  ok: " if not wrong else "ОШИБКА:", name, wrong)
    for line in why(f"{HOME}/{name}.log") if wrong else []:
        print("     ", line[:260])
sys.exit(1 if any(bad.values()) else 0)
