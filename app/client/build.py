#!/usr/bin/env python3
"""build.py 2.14.0 - собирает client/out/lancamp-client.jar: меню лагеря внутри Minecraft.

Нужен JDK 25. Игра и библиотеки качаются с серверов Mojang и Fabric только для компиляции и в jar не попадают.
"""
import concurrent.futures as cf, glob, hashlib, json, os, shutil, subprocess, sys, tempfile, time, urllib.request, zipfile

GAME, LOADER = "26.4.1", "0.20.1"  # версия игры, под которую написано меню
FITS = ">=26.4 <26.5"  # где его пробовать: если что-то не подойдёт, останется обычное меню
here = os.path.dirname(os.path.abspath(__file__))


def get(url, sha1=None):
    for n in range(4):
        try:
            data = urllib.request.urlopen(urllib.request.Request(url, headers={"User-Agent": "oism1774/LANCamp"}), timeout=60).read()
            break
        except OSError:
            if n == 3:
                raise
            time.sleep(3)
    if sha1 and hashlib.sha1(data).hexdigest() != sha1:
        sys.exit("bad checksum: " + url)
    return data


def main():
    version = sys.argv[1] if len(sys.argv) > 1 else "0.0.0"
    versions = json.loads(get("https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"))["versions"]
    v = json.loads(get(next(x["url"] for x in versions if x["id"] == GAME)))
    fabric = json.loads(get(f"https://meta.fabricmc.net/v2/versions/loader/{GAME}/{LOADER}/profile/json"))
    jobs = [(v["downloads"]["client"]["url"], v["downloads"]["client"]["sha1"])]
    jobs += [(a["url"], a["sha1"]) for x in v["libraries"] if "natives" not in x["name"] for a in [x["downloads"]["artifact"]]]
    for x in fabric["libraries"]:
        g, n, ver = x["name"].split(":")[:3]
        jobs.append((f"{x['url']}{g.replace('.', '/')}/{n}/{ver}/{n}-{ver}.jar", None))
    with tempfile.TemporaryDirectory() as tmp:
        def save(job):
            path = f"{tmp}/{hashlib.sha1(job[0].encode()).hexdigest()}.jar"
            open(path, "wb").write(get(*job))
            return path
        with cf.ThreadPoolExecutor(16) as pool:
            jars = list(pool.map(save, dict(jobs).items()))
        classes = tmp + "/classes"
        subprocess.run(["javac", "-proc:none", "--release", "25", "-encoding", "UTF-8", "-d", classes, "-cp", ":".join(jars),
                        *glob.glob(here + "/src/**/*.java", recursive=True)], check=True)
        for f in os.listdir(here + "/res"):
            text = open(f"{here}/res/{f}", encoding="utf-8").read().replace("@VERSION@", version).replace("@GAME@", FITS)
            open(f"{classes}/{f}", "w", encoding="utf-8").write(text)
        os.makedirs(here + "/out", exist_ok=True)
        out = here + "/out/lancamp-client.jar"
        with zipfile.ZipFile(out + ".tmp", "w", zipfile.ZIP_DEFLATED) as z:  # без дат: одинаковый код даёт одинаковый файл
            for path in sorted(glob.glob(classes + "/**/*", recursive=True)):
                if os.path.isfile(path):
                    z.writestr(zipfile.ZipInfo(os.path.relpath(path, classes)), open(path, "rb").read(), zipfile.ZIP_DEFLATED)
            z.writestr(zipfile.ZipInfo("LICENSE"), open(here + "/../../LICENSE").read(), zipfile.ZIP_DEFLATED)
        shutil.move(out + ".tmp", out)
    print(out, os.path.getsize(out))


main()
