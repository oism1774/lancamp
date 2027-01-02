# Как собрать и поправить LANCamp

Идею или ошибку опиши в [issue](https://github.com/oism1774/lancamp/issues), прежде чем писать большой код: LANCamp делается для одной компании друзей, и не всё в него впишется. Уязвимости - [закрытым сообщением](SECURITY.md).

## Собрать

Нужен свежий [Go](https://go.dev/dl/).

```bash
cd app
go run .        # программа. На Linux нужны libwebkit2gtk-4.1-0, xdg-utils и zenity
go test .

cd ../link
go test .       # служба
```

Установщик и пакеты собирает `app/build.sh 0.0.1` на Linux, для него нужны `binutils-mingw-w64-x86-64`, `libarchive-tools`, `rpm` и JDK 25: он собирает меню внутри Minecraft (`app/client`). Сайт: `cd site && npm ci && npm run dev`.

## Перед пушем

```bash
(cd app && go vet -unsafeptr=false . && go test .)
(cd link && go vet . && go test .)
shellcheck deploy/* app/build.sh test/linux/install.sh
```

То же самое, а ещё настоящую установку на Windows, прогоняет GitHub для каждой ветки. Выкатывается только `main`.

Начальный набор модов (`starter` в `link/mods.go`) ещё запускается в настоящем Minecraft: `test/game/play.py`, в Actions это «Моды в игре». Снимки экрана лежат в логе строками `SHOT`.

## Правила

- **Вышла новая версия Minecraft** - проверь меню в `app/client`: версии в `client/build.py` и `menuGame` в `app/menu.go`. Пока они старые, игра открывается с обычным меню.
- **Пуш в `main` с изменениями в `app/`, `link/` или `deploy/` сразу выходит всем.** Большое - сначала в отдельной ветке. Подробности в [docs/release.md](docs/release.md).
- **Версию в коде не пишем**, её ставит сборка. Крупная версия - файл `VERSION`.
- **Новая программа должна работать со старой службой** хотя бы несколько минут, и наоборот.
- **`LANCamp-Setup.exe` нельзя переименовать или разделить.** Это и установщик, и файл, из которого обновляются установленные копии.
- **Строки интерфейса английские**, перевод в `app/ui/ru.json`. Полноту проверяет `TestTranslated`.
- **Библиотеки лежат в `app/vendor`** и сверяются с оригиналом. Своя правка одна, в `app/vendor.patch`. После обновления: `go mod vendor`, потом `patch -p2 < vendor.patch`.
- **Обновил Freesm в наборе** - поменяй версию и ссылку на исходники: `launcherSource` в `app/kit.go`, там же список мест.
- **Ключи, `accounts.json` и содержимое `/etc/lancamp-link.env`** в репозиторий не попадают.

Отправляя код, ты соглашаешься, что он выходит под [GPLv3](LICENSE) или новее.
