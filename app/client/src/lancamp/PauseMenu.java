package lancamp;

import net.minecraft.client.gui.GuiGraphicsExtractor;
import net.minecraft.client.gui.components.Button;
import net.minecraft.client.gui.screens.PauseScreen;
import net.minecraft.client.gui.screens.Screen;

/** Меню на Esc: только то, чем пользуются. Остальное игры и модов - за кнопкой «Ещё». */
final class PauseMenu extends Screen {
	PauseMenu() {
		super(Camp.say("Pause", "Пауза"));
	}

	@Override
	protected void init() {
		int x = width / 2 - 100, y = Math.max(40, height / 2 - 48);
		addRenderableWidget(Button.builder(Camp.say("Continue", "Продолжить"), b -> onClose()).bounds(x, y, 200, 20).build());
		addRenderableWidget(Button.builder(Camp.say("Settings", "Настройки"), b -> minecraft.gui.setScreen(new SettingsScreen(this))).bounds(x, y + 24, 98, 20).build());
		addRenderableWidget(Button.builder(Camp.say("More...", "Ещё..."), b -> Camp.openVanilla(new PauseScreen(true))).bounds(x + 102, y + 24, 98, 20).build());
		addRenderableWidget(Button.builder(Camp.say("Disconnect", "Отключиться"), b -> {
			b.active = false;
			Camp.leave();
		}).bounds(x, y + 56, 98, 20).build());
		addRenderableWidget(Button.builder(Camp.say("Close the game", "Закрыть игру"), b -> minecraft.stop()).bounds(x + 102, y + 56, 98, 20).build());
	}

	@Override
	public void extractRenderState(GuiGraphicsExtractor g) {
		int y = Math.max(40, height / 2 - 48) - 24, wide = Logo.WORD_W * 2, x = (width - wide) / 2;
		Logo.word(g, x + 1, y + 1, 2, 0xFF2A1B3D);
		Logo.word(g, x, y, 2, 0xFFFFC067);
		super.extractRenderState(g);
	}
}
