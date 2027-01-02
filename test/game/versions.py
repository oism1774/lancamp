"""Пускает ли вход лагеря в разные версии игры. Всё настоящее: набор лагеря с лаунчером, сервер входа Drasl, сервер Paper.

versions.py версия папка - поднимает сервер этой версии, заходит в него через лаунчер и ждёт, пока сервер увидит игрока.
"""
import base64, hashlib, json, os, re, shutil, socket, subprocess, sys, threading, time, urllib.request

GAME, HOME = sys.argv[1], os.path.abspath(sys.argv[2])
AUTH = "http://127.0.0.1:25585"
AGENT = {"User-Agent": "oism1774/LANCamp test (lancamp.khandev.xyz)"}
INJECTOR = ("https://github.com/yushijinhun/authlib-injector/releases/download/v1.2.8/authlib-injector-1.2.8.jar",
            "9c7f4343e6c82034958ffb48c14a2cb0c85928be7283103ce17da00c6d5a7b10")
KIT = "https://lancamp-files-khandev.s3.eu-north-1.amazonaws.com/LANCamp.tar.gz"


def get(url, data=None):
    head = dict(AGENT, **({"Content-Type": "application/json"} if data is not None else {}))
    body = json.dumps(data).encode() if data is not None else None
    return urllib.request.urlopen(urllib.request.Request(url, body, head), timeout=180).read()


def java(game):
    n = tuple(int(x) for x in (game + ".0").split(".")[:3])
    return 25 if n[0] > 1 else 21 if n >= (1, 20, 5) else 17 if n >= (1, 17) else 8


def shot(name):
    subprocess.run(["import", "-window", "root", "-quality", "70", f"{HOME}/{name}.jpg"], check=False)
    if os.path.exists(f"{HOME}/{name}.jpg"):
        print("SHOT", name, base64.b64encode(open(f"{HOME}/{name}.jpg", "rb").read()).decode(), flush=True)


def tail(path, n=40):
    print(f"--- {path}")
    if os.path.exists(path):
        print("\n".join(open(path, errors="replace").read().splitlines()[-n:])[-6000:], flush=True)


def wait(test, limit):
    end = time.time() + limit
    while time.time() < end:
        if test():
            return True
        time.sleep(1)
    return False


os.makedirs(HOME, exist_ok=True)
# вход
get(AUTH + "/drasl/api/v3/users", {"username": "tester", "password": "test-only-password"})
s = json.loads(get(AUTH + "/authlib-injector/authserver/authenticate", {"username": "tester", "password": "test-only-password", "clientToken": "c" * 32, "requestUser": True, "agent": {"name": "Minecraft", "version": 1}}))

# сервер
srv = HOME + "/server"
os.makedirs(srv, exist_ok=True)
build = json.loads(get(f"https://fill.papermc.io/v3/projects/paper/versions/{GAME}/builds"))[0]
open(srv + "/server.jar", "wb").write(get(build["downloads"]["server:default"]["url"]))
jar = get(INJECTOR[0])
assert hashlib.sha256(jar).hexdigest() == INJECTOR[1]
open(srv + "/authlib-injector.jar", "wb").write(jar)
open(srv + "/eula.txt", "w").write("eula=true\n")
open(srv + "/server.properties", "w").write("online-mode=true\nenforce-secure-profile=false\nview-distance=4\nwhite-list=false\nlevel-type=flat\nspawn-protection=0\n")
home = os.environ[f"JAVA_HOME_{java(GAME)}_X64"]
args = [home + "/bin/java", "-Xmx1500M", "-Dlog4j2.formatMsgNoLookups=true", f"-javaagent:authlib-injector.jar={AUTH}/authlib-injector", "-Dterminal.jline=false", "-Dterminal.ansi=false", "-jar", "server.jar", "nogui"]
out = srv + "/out.txt"
server = subprocess.Popen(args, cwd=srv, stdin=subprocess.PIPE, stdout=open(out, "w"), stderr=subprocess.STDOUT, text=True)
text = lambda: open(out, errors="replace").read()
print(f"== {GAME}: Paper {build['id']}, Java {java(GAME)}", flush=True)
if not wait(lambda: "Done (" in text() or server.poll() is not None, 300) or "Done (" not in text():
    tail(out)
    sys.exit("the server didn't start")

# Дыра Log4Shell: сервер не должен ходить по ссылкам из чата.
hits, trap = [], socket.create_server(("127.0.0.1", 0))
threading.Thread(target=lambda: hits.append(trap.accept()), daemon=True).start()
server.stdin.write("say ${jndi:ldap://127.0.0.1:%d/a}\n" % trap.getsockname()[1]); server.stdin.flush()
time.sleep(4)
print("log4shell:", "OPEN" if hits else "closed", flush=True)

# игра
subprocess.run(f"curl -sSf '{KIT}' | tar xz -C '{HOME}'", shell=True, check=True)
kit = next(f"{HOME}/{d}" for d in os.listdir(HOME) if os.path.exists(f"{HOME}/{d}/FreesmLauncher"))
inst = f"{kit}/instances/camp-{GAME}"
os.makedirs(inst)
open(inst + "/instance.cfg", "w").write(f"[General]\nConfigVersion=1.3\nInstanceType=OneSix\nname=LANCamp {GAME}\niconKey=default\n")
open(inst + "/mmc-pack.json", "w").write(json.dumps({"formatVersion": 1, "components": [{"uid": "net.minecraft", "version": GAME, "important": True}]}))
root = inst + "/minecraft"
os.makedirs(root)
open(root + "/options.txt", "w").write("renderDistance:4\nskipMultiplayerWarning:true\nonboardAccessibility:false\ntutorialStep:none\npauseOnLostFocus:false\n")
p = s["selectedProfile"]
open(kit + "/accounts.json", "w").write(json.dumps({"formatVersion": 3, "accounts": [{"active": True, "type": "Custom", "auth-url": AUTH + "/authlib-injector", "login-url": "/authserver/authenticate", "refresh-url": "/authserver/refresh",
    "custom-client-id": s["clientToken"], "profile": {"id": p["id"], "name": p["name"], "capes": []}, "ygg": {"iat": int(time.time()), "token": s["accessToken"]}}]}))
print("kit config:", [l for l in open(kit + "/freesmlauncher.cfg").read().splitlines() if "ava" in l] if os.path.exists(kit + "/freesmlauncher.cfg") else os.listdir(kit))
game = subprocess.Popen([kit + "/FreesmLauncher", "--launch", f"camp-{GAME}", "--server", "127.0.0.1:25565"], cwd=kit, stdout=open(HOME + "/launcher.txt", "w"), stderr=subprocess.STDOUT)
start = time.time()
ok = wait(lambda: "tester joined the game" in text() or "tester[/127" in text() and "logged in with entity id" in text(), 600)
time.sleep(12 if ok else 0)
shot(GAME)
for d in ("java", "runtime"):
    if os.path.isdir(f"{kit}/{d}"):
        print("java in the kit:", os.listdir(f"{kit}/{d}"))
print(f"RESULT {GAME}: {'IN' if ok else 'NOT IN'} after {int(time.time() - start)} s", flush=True)
if not ok:
    tail(out); tail(HOME + "/launcher.txt"); tail(root + "/logs/latest.log")
    for f in sorted(os.listdir(kit + "/logs")) if os.path.isdir(kit + "/logs") else []:
        tail(f"{kit}/logs/{f}", 60)
subprocess.run(["pkill", "-f", HOME], check=False)
sys.exit(0 if ok and not hits else 1)
