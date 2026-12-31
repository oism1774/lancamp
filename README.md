<p align="center">
  <a href="https://oism1774.github.io/lancamp/"><img src="site/public/og.png" alt="LANCamp: ночная поляна в лесу, друзья у костра" width="720"></a>
</p>

<h1 align="center">LANCamp</h1>

<p align="center">
  Скачал, нажал «Играть», и ты уже с друзьями на сервере. Сейчас Minecraft, дальше войс, чат и кинозал.<br>
  <em>A self-hosted camp for a group of friends. It starts with Minecraft.</em>
</p>

<p align="center">
  <a href="https://github.com/oism1774/lancamp/releases/latest"><img alt="Последняя версия" src="https://img.shields.io/github/v/release/oism1774/lancamp?label=%D0%B2%D0%B5%D1%80%D1%81%D0%B8%D1%8F&color=ff8a3d"></a>
  <a href="https://github.com/oism1774/lancamp/actions/workflows/release.yml"><img alt="Релиз" src="https://github.com/oism1774/lancamp/actions/workflows/release.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/oism1774/lancamp/actions/workflows/security.yml"><img alt="Безопасность" src="https://github.com/oism1774/lancamp/actions/workflows/security.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="GPLv3" src="https://img.shields.io/badge/%D0%BB%D0%B8%D1%86%D0%B5%D0%BD%D0%B7%D0%B8%D1%8F-GPLv3-8a7cf2"></a>
</p>

## Скачать

| Система | Файл |
| --- | --- |
| Windows 10 и 11 | [LANCamp-Setup.exe](https://github.com/oism1774/lancamp/releases/latest/download/LANCamp-Setup.exe) |
| Debian и Ubuntu | [lancamp.deb](https://github.com/oism1774/lancamp/releases/latest/download/lancamp.deb) |
| Arch, Omarchy, Manjaro | [lancamp.pkg.tar.zst](https://github.com/oism1774/lancamp/releases/latest/download/lancamp.pkg.tar.zst) |
| Fedora, Nobara | [lancamp.rpm](https://github.com/oism1774/lancamp/releases/latest/download/lancamp.rpm) |

Как поставить, с картинками: [Windows](https://oism1774.github.io/lancamp/#windows), [Debian](https://oism1774.github.io/lancamp/#debian), [Arch](https://oism1774.github.io/lancamp/#arch), [Fedora](https://oism1774.github.io/lancamp/#fedora). На Windows программа дальше обновляется сама.

Лагерь закрытый: программа открыта для всех, а в наши миры пускает только хозяин.

## Что умеет

**Для друзей.** Одна кнопка «Играть»: программа сама ставит Minecraft, моды и обновления. Вход через Ely.by, свои скины, ресурс-паки, видно, кто сейчас в игре.

**Для хозяина.** Всё управление внутри программы, без панели:

- пространства: у каждого свои люди и свои миры;
- новый мир в пару кликов: порт, память, whitelist и ночной бэкап настраиваются сами;
- консоль, игроки, файлы сервера, правила мира, загрузка своей карты;
- моды и плагины из Modrinth, обязательные моды для отдельных миров.

**Скоро.** Войс, чат и кинозал.

## Как устроено

```mermaid
flowchart LR
  app["Программа<br>app/"] -->|вход, миры, моды, админка| link["Служба lancamp-link<br>link/"]
  link --> ely["Ely.by<br>вход и скины"]
  link --> drasl["Drasl<br>аккаунты лагеря"]
  link --> pelican["Pelican<br>серверы игры"]
  app -->|запускает| game["Freesm Launcher<br>и Minecraft"]
  game --> worlds["Миры"]
  pelican --> worlds
```

| Папка | Что внутри |
| --- | --- |
| [`app/`](app) | программа для Windows и Linux: Go и системный webview, без Electron |
| [`link/`](link) | служба на сервере, только стандартная библиотека Go |
| [`site/`](site) | страница скачивания на Astro |
| [`deploy/`](deploy) | сборка, выкатка и автообновление сервера |
| [`test/`](test) | проверка установки на настоящих Windows, Debian, Arch и Fedora |
| [`docs/`](docs) | [как выходит релиз](docs/release.md) |

Собрать и проверить у себя: [CONTRIBUTING.md](CONTRIBUTING.md). Нашёл уязвимость: [SECURITY.md](SECURITY.md).

## Лицензия

[GPLv3](LICENSE) или новее. Код можно читать, менять и раздавать, но переделки, которые раздаёшь другим, тоже должны быть открыты.

LANCamp запускает игру через [Freesm Launcher](https://github.com/FreesmTeam/FreesmLauncher), мы поставляем его без изменений. Остальные проекты, на которых всё держится, перечислены в [licenses.txt](app/ui/licenses.txt).

Minecraft - товарный знак Mojang Synergies AB. LANCamp не официальный продукт Minecraft, не одобрен Mojang или Microsoft и не связан с ними.
