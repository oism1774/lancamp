#!/usr/bin/env python3
"""Запускает настоящий Minecraft с модами лагеря: сначала все сразу, потом каждый шейдер.

play.py mods.json папка - mods.json это ответ lancamp-link (/mods).
MAPS=1 - только снимки миникарт для app/ui/maps: один мир, одно место, экран 1280x720.
Нужны Java, Xvfb (DISPLAY), xdotool и ImageMagick. В сеть игра не входит: мир одиночный.
"""
import base64, concurrent.futures as cf, hashlib, json, os, shutil, subprocess, sys, time, urllib.parse, urllib.request

LIST, HOME = json.load(open(sys.argv[1])), os.path.abspath(sys.argv[2])
MAPS = os.environ.get("MAPS")
GAME, W, H = HOME + "/game", *((1280, 720) if MAPS else (854, 480))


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
            click(W // 2, H * 236 // 480)  # «Одиночная игра»
            time.sleep(6)
            shot(name + "-create")
            click(W // 2 - H * 158 // 480, H - H * 34 // 480)  # «Создать новый мир»
        bad = bad or wait(["joined the game", "logged in with entity id"], 420)
        if not bad:
            time.sleep(75 if shader or MAPS else 45)  # программная отрисовка медленная
            if game.poll() is not None:
                bad = f"the game closed with code {game.returncode}"
        shot(name)
        if not bad and not shader:
            subprocess.run(["xdotool", "key", "e"], check=False)
            time.sleep(8)
            shot(name + "-inventory")
            if MAPS:
                subprocess.run(["xdotool", "key", "Escape", "sleep", "3", "key", "m"], check=False)
                time.sleep(8)
                subprocess.run(["xdotool", "key", "Escape"], check=False)
                time.sleep(12)
                shot(name + "-after")  # подсказка VoxelMap уходит, когда откроешь карту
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


def map_pictures(command):
    """Мир создаём без миникарт, потом открываем его копию с каждой."""
    maps = only("")
    bad = {"world": play(command, "world", create=True)}
    shutil.copytree(GAME + "/saves", HOME + "/saves")
    for slug in maps if not bad["world"] else []:
        only(slug)
        shutil.rmtree(GAME + "/saves")
        shutil.copytree(HOME + "/saves", GAME + "/saves")
        bad[slug] = play(command, "map-" + slug)
    return bad


def learn(command):
    command[1:1] = ["-XX:+UseZGC"]
    import zipfile, re
    z = zipfile.ZipFile(HOME + "/client.jar")
    names = [n[:-6] for n in z.namelist() if re.search(r"resources/sounds/(Elytra|Riding|Minecart|Bee|Underwater|Abstract)[A-Za-z]*Sound[A-Za-z]*\\.class$", n)]
    print("SAID", names)
    for n in names:
        if re.search("Elytra|Riding", n):
            t = subprocess.run(["javap", "-p", "-c", "-cp", HOME + "/client.jar", n.replace("/", ".")], capture_output=True, text=True).stdout
            for l in t.splitlines()[:75]:
                print("CODE", l)
    only("journeymap")
    os.makedirs(GAME + "/config/sound_physics_remastered", exist_ok=True)
    open(GAME + "/config/sound_physics_remastered/sound_rates.properties", "w").write("minecraft\\:item.elytra.flying=0\nminecraft:entity.minecart.inside=0\n")
    open(GAME + "/config/sodium-options.json", "w").write('{"notifications":{"has_edited_fullscreen_option":true}}')
    bad = play(command, "zgc", create=True)
    for l in open(HOME + "/zgc.log", errors="replace"):
        if "ound physics" in l or "sound rate" in l or "odium" in l and ("ERROR" in l or "WARN" in l):
            print("SAID", l.strip()[:300])
    for l in open(GAME + "/config/sound_physics_remastered/sound_rates.properties"):
        if "=0" in l or "= 0" in l or "elytra" in l or "minecart" in l or "riding" in l or l.startswith("#"):
            print("RATE", l.rstrip())
    print("SCREEN", [x for x in open(GAME + "/options.txt").read().split("\n") if "ullscreen:" in x and "key" not in x], open(GAME + "/config/sodium-options.json").read().replace("\n", "")[-260:])
    return {"zgc": bad}


def learn_old(command):
    import gzip, zipfile, glob
    def out(name, data):
        b = base64.b64encode(gzip.compress(json.dumps(data, ensure_ascii=False).encode())).decode()
        for i in range(0, len(b), 30000):
            print("DATA", name, b[i:i + 30000], flush=True)
    info = {}
    for m in LIST["mods"]:
        p = get("https://api.modrinth.com/v2/project/" + m["slug"])
        info[m["slug"]] = {k: p[k] for k in ("title", "description", "body", "gallery", "icon_url", "client_side", "server_side")}
    out("info", info)
    lang = {}
    def dig(z, n):
        for f in z.namelist():
            if f.endswith(("lang/en_us.json", "lang/ru_ru.json")):
                try:
                    d = json.loads(z.read(f).decode("utf-8-sig"), strict=False)
                except Exception:
                    continue
                for k, v in d.items():
                    if isinstance(v, str) and len(v) < 200:
                        lang.setdefault(k, {})[f[-10:-8]] = v
            if f.endswith(".jar") and n < 2:
                import io
                try:
                    dig(zipfile.ZipFile(io.BytesIO(z.read(f))), n + 1)
                except Exception:
                    pass
    for j in glob.glob(GAME + "/mods/*.jar"):
        dig(zipfile.ZipFile(j), 0)
    maps, keys, bad = only("xaeros-minimap"), {}, {}
    for i, slug in enumerate(maps):
        only(slug)
        if i:
            os.rename(GAME + "/saves", f"{HOME}/off/saves-{slug}")
        bad[slug] = play(command, "keys-" + slug, create=True)
        keys[slug] = [x for x in open(GAME + "/options.txt").read().split("\n") if x.startswith("key_")]
    names = {x.split(":")[0][4:] for v in keys.values() for x in v}
    out("keys", {"keys": keys, "lang": {k: v for k, v in lang.items() if k in names or "key" in k.lower()}})
    return bad


if MAPS:
    LIST["mods"] = [m for m in LIST["mods"] if m.get("group") == "map" and m["slug"] != "xaeros-world-map"]
command = install()
open(GAME + "/options.txt", "w").write(os.environ.get("OPTIONS", ""))
shaders = [(m["slug"], f["name"]) for m in LIST["mods"] if m["kind"] == "shader" for f in m["files"] if f["dir"] == "shaderpacks"]
maps = only("xaeros-minimap")
bad = learn(command) if os.environ.get("LEARN") else map_pictures(command) if MAPS else {"all-mods": play(command, "all-mods", create=True)}
if "all-mods" in bad and not bad["all-mods"]:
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
