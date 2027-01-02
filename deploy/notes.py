#!/usr/bin/env python3
"""Текст релиза: что написано для друзей в app/ui/news.json, а если про эту версию там пусто - список коммитов."""
import json, subprocess, sys

version = sys.argv[1]
run = lambda *a: subprocess.run(["git", *a], capture_output=True, text=True).stdout.strip()
news = next((n["ru"] for n in json.load(open("app/ui/news.json")) if n["v"] == version), None)
if news:
    print("**" + news["title"] + "**")
    for name, rows in (("Новое", news.get("new")), ("Исправлено", news.get("fixed"))):
        if rows:
            print(f"\n{name}:\n\n" + "\n".join("- " + r for r in rows))
else:
    print(f"::warning::В app/ui/news.json нет записи про {version}: друзьям после обновления ничего не покажем", file=sys.stderr)
    last = run("describe", "--tags", "--abbrev=0", "--match", "v*")
    print(run("log", "--format=- %s", (last + ".." if last else "") + "HEAD"))
