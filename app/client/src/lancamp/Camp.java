package lancamp;

import com.google.gson.JsonObject;
import com.google.gson.JsonParser;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Locale;
import lancamp.mixin.DisconnectedScreenAccess;
import net.fabricmc.loader.api.FabricLoader;
import net.minecraft.client.Minecraft;
import net.minecraft.client.gui.screens.ConnectScreen;
import net.minecraft.client.gui.screens.DisconnectedScreen;
import net.minecraft.client.gui.screens.PauseScreen;
import net.minecraft.client.gui.screens.Screen;
import net.minecraft.client.gui.screens.TitleScreen;
import net.minecraft.client.gui.screens.multiplayer.JoinMultiplayerScreen;
import net.minecraft.client.multiplayer.ClientLevel;
import net.minecraft.client.multiplayer.ServerData;
import net.minecraft.client.multiplayer.resolver.ServerAddress;
import net.minecraft.network.chat.Component;
import net.minecraft.network.chat.MutableComponent;

/** Какой экран показать вместо обычного и куда возвращаться. */
public final class Camp {
	static final String NAME = "LANCamp";
	private static String server = "", world = "";
	private static boolean loaded, vanilla;

	private Camp() {}

	/** Ошибка в нашем меню не должна ронять игру: тогда остаётся обычный экран. */
	public static Screen swap(Screen screen) {
		try {
			return choose(screen);
		} catch (RuntimeException | LinkageError e) {
			System.err.println("[LANCamp] menu: " + e);
			return screen;
		}
	}

	private static Screen choose(Screen screen) {
		Minecraft game = Minecraft.getInstance();
		if (vanilla) { // человек сам попросил обычное меню
			vanilla = false;
			return screen;
		}
		ServerData now = game.getCurrentServer();
		if (now != null && !now.ip.isEmpty()) {
			if (!now.ip.equals(server())) world = "";
			server = now.ip;
		}
		if (screen instanceof PauseScreen pause && pause.showsPauseMenu()) return new PauseMenu();
		if (server().isEmpty()) return screen; // игру открыли не из LANCamp, возвращаться некуда
		if (screen instanceof DisconnectedScreen gone) {
			Component why = ((DisconnectedScreenAccess) gone).lancamp$details().reason();
			String raw = why.getString().toLowerCase(Locale.ROOT);
			if (raw.contains("refused") || raw.contains("timed out") || raw.contains("no route")) { // словами, а не кодом ошибки
				why = say("The world is off or unreachable. Ask the camp's admin to turn it on.", "Мир выключен или недоступен. Попроси хозяина лагеря включить его.");
			}
			return new CampScreen(gone.getTitle(), why);
		}
		if (screen instanceof TitleScreen || screen instanceof JoinMultiplayerScreen || screen == null && game.level == null) return new CampScreen(null, null);
		return screen;
	}

	/** Открыть экран игры как он есть, без подмены. */
	static void openVanilla(Screen screen) {
		vanilla = true;
		Minecraft.getInstance().gui.setScreen(screen);
	}

	/** Адрес и название мира кладёт LANCamp перед запуском. */
	private static String server() {
		if (!loaded) {
			loaded = true;
			try {
				Path file = FabricLoader.getInstance().getConfigDir().resolve("lancamp.json");
				JsonObject o = JsonParser.parseString(Files.readString(file)).getAsJsonObject();
				server = o.get("server").getAsString();
				world = o.get("world").getAsString();
			} catch (Exception e) {
				server = "";
			}
		}
		return server;
	}

	static String world() {
		return world;
	}

	static void connect() {
		Minecraft game = Minecraft.getInstance();
		ServerData data = new ServerData(world.isEmpty() ? NAME : world, server(), ServerData.Type.OTHER);
		ConnectScreen.startConnecting(new CampScreen(null, null), game, ServerAddress.parseString(server()), data, false, null);
	}

	static void leave() {
		Minecraft.getInstance().disconnectFromWorld(ClientLevel.DEFAULT_QUIT_MESSAGE);
	}

	static boolean has(String mod) {
		return FabricLoader.getInstance().isModLoaded(mod);
	}

	static String version(String mod) {
		return FabricLoader.getInstance().getModContainer(mod).map(m -> m.getMetadata().getVersion().getFriendlyString()).orElse("");
	}

	/** Язык берём у игры: для русского свой текст, для остальных английский. */
	static MutableComponent say(String en, String ru) {
		return Component.literal(Minecraft.getInstance().options.languageCode.startsWith("ru") ? ru : en);
	}
}
