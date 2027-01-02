package lancamp;

import net.minecraft.client.gui.GuiGraphicsExtractor;
import net.minecraft.client.gui.components.Button;
import net.minecraft.client.gui.screens.Screen;
import net.minecraft.client.gui.screens.TitleScreen;
import net.minecraft.network.chat.Component;

/** Вместо главного меню: вернуться в мир, настройки, закрыть игру. */
final class CampScreen extends Screen {
	private final Component what, why; // связь оборвалась: что случилось и почему
	private int top, buttons;

	CampScreen(Component what, Component why) {
		super(Component.literal(Camp.NAME));
		this.what = what;
		this.why = why;
	}

	@Override
	protected void init() {
		int lost = why == null ? 0 : 14 + Math.min(4, font.split(why, 300).size()) * 10;
		int all = 74 + lost + 3 * 24;
		top = Math.max(8, (height - 26 - all) / 2);
		buttons = top + 74 + lost;
		int x = width / 2 - 100;
		Component back = why != null ? Camp.say("Connect again", "Подключиться снова")
			: Camp.world().isEmpty() ? Camp.say("Back to the game", "Вернуться в игру") : Camp.say("Back to ", "Вернуться: ").append(Camp.world());
		addRenderableWidget(Button.builder(back, b -> Camp.connect()).bounds(x, buttons, 200, 20).build());
		boolean clips = Camp.has("flashback"); // записи игры живут в обычном главном меню
		addRenderableWidget(Button.builder(Camp.say("Settings", "Настройки"), b -> minecraft.gui.setScreen(new SettingsScreen(this))).bounds(x, buttons + 24, clips ? 98 : 200, 20).build());
		if (clips) {
			addRenderableWidget(Button.builder(Camp.say("Recordings", "Записи"), b -> Camp.openVanilla(new TitleScreen())).bounds(x + 102, buttons + 24, 98, 20).build());
		}
		addRenderableWidget(Button.builder(Camp.say("Close the game", "Закрыть игру"), b -> minecraft.stop()).bounds(x, buttons + 48, 200, 20).build());
	}

	@Override
	public void extractBackground(GuiGraphicsExtractor g) {
		extractPanorama(g);
		g.fillGradient(0, 0, width, height, 0xB00B0C20, 0xE0140F26);
	}

	@Override
	public void extractRenderState(GuiGraphicsExtractor g) {
		int size = 4, wide = Logo.FIRE_W + 10 + Logo.WORD_W * size, x = (width - wide) / 2;
		Logo.fire(g, x, top + (44 - Logo.FIRE_H) / 2);
		int wx = x + Logo.FIRE_W + 10, wy = top + (44 - Logo.WORD_H * size) / 2;
		Logo.word(g, wx + 2, wy + 2, size, 0xFF2A1B3D);
		Logo.word(g, wx, wy, size, 0xFFFFC067);
		g.centeredText(font, Camp.say("powered by Minecraft", "работает на Minecraft"), width / 2, top + 48, 0xFFB9B4D6);
		if (why != null) {
			g.centeredText(font, what, width / 2, top + 66, 0xFFFF8A3D);
			int y = top + 78, n = 0;
			for (var line : font.split(why, 300)) {
				if (n++ == 4) break;
				g.centeredText(font, line, width / 2, y, 0xFFE8E4F5);
				y += 10;
			}
		}
		g.text(font, "Minecraft " + Camp.version("minecraft"), 4, height - 11, 0xFF9C97BC);
		Component rights = Component.translatable("title.credits"); // строка самой игры, не меняем
		g.text(font, rights, width - font.width(rights) - 4, height - 11, 0xFFFFFFFF);
		g.centeredText(font, Camp.say("Not an official Minecraft product", "Неофициальный проект, не связан с Mojang и Microsoft"), width / 2, height - 22, 0xFF77729A);
		super.extractRenderState(g);
	}

	@Override
	public boolean shouldCloseOnEsc() {
		return false;
	}
}
