"""События в настоящем сервере: датапаки с Modrinth кладём в пустой мир и запускаем Paper, как это делает лагерь."""
import hashlib, json, os, re, shutil, subprocess, sys, time, urllib.request

GAME = "26.4.1"
AGENT = {"User-Agent": "oism1774/LANCamp test (lancamp.khandev.xyz)"}


def get(url):
    return urllib.request.urlopen(urllib.request.Request(url, headers=AGENT), timeout=120).read()


events, home = json.load(open(sys.argv[1])), sys.argv[2]
os.makedirs(home, exist_ok=True)
builds = json.loads(get(f"https://fill.papermc.io/v3/projects/paper/versions/{GAME}/builds"))
jar = builds[0]["downloads"]["server:default"]
open(f"{home}/paper.jar", "wb").write(get(jar["url"]))
print("Paper", GAME, builds[0]["id"], builds[0].get("channel"))
bad = []
for e in events:
    for d in os.listdir(home):
        if d.startswith("world"):
            shutil.rmtree(f"{home}/{d}")
    os.makedirs(f"{home}/world/datapacks")
    for f in e["files"]:
        data = get(f["url"])
        assert hashlib.sha512(data).hexdigest() == f["sha512"]
        open(f"{home}/world/datapacks/{f['name']}", "wb").write(data)
    open(f"{home}/eula.txt", "w").write("eula=true\n")
    open(f"{home}/server.properties", "w").write("online-mode=false\nview-distance=4\nsimulation-distance=4\n")
    p = subprocess.Popen(["java", "-Xmx2G", "-jar", "paper.jar", "--nogui"], cwd=home, stdin=subprocess.PIPE, stdout=open(f"{home}/out.txt", "w"), stderr=subprocess.STDOUT, text=True)
    read = lambda: open(f"{home}/out.txt", errors="replace").read()
    start = time.time()
    while p.poll() is None and "Done (" not in read() and time.time() - start < 240:
        time.sleep(1)
    up = "Done (" in read()
    if up:
        # Пустота: по углам на всю высоту нет ни одного блока.
        for line in ["datapack list enabled", "forceload add 320 320", "forceload add -320 320"]:
            p.stdin.write(line + "\n"); p.stdin.flush()
        time.sleep(12)
        for x, z in ((325, 325), (-315, 325)):
            for y in (-40, 0, 30, 50, 60):
                p.stdin.write(f"execute unless block {x} {y} {z} minecraft:air run say SOLID {x} {y} {z}\n")
        p.stdin.flush(); time.sleep(3)
    log = read()
    if p.poll() is None:
        p.stdin.write("stop\n"); p.stdin.flush()
        try: p.wait(60)
        except subprocess.TimeoutExpired: p.kill()
    on = re.search(r"There are \d+ data pack\(s\) enabled: (.*)", log)
    missing = [f["name"] for f in e["files"] if not on or f"file/{f['name']}" not in on[1]]
    errors = [l for l in log.splitlines() if "ERROR" in l]
    print(f"\n== {e['slug']} {e['number']}: up={up} {int(time.time() - start)}s, void={'SOLID' not in log}, errors={len(errors)}, missing={missing}")
    for l in errors[:4]: print("  ", l[:220])
    if not up: print("\n".join(log.splitlines()[-15:]))
    if not up or missing: bad.append(e["slug"])
print("\nDidn't work:", bad or "none")
sys.exit(len(bad) == len(events))
