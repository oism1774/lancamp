package lancamp;

import java.util.List;
import net.minecraft.client.OptionInstance;
import net.minecraft.client.Options;
import net.minecraft.client.gui.GuiGraphicsExtractor;
import net.minecraft.client.gui.components.Button;
import net.minecraft.client.gui.screens.Screen;
import net.minecraft.client.gui.screens.options.LanguageSelectScreen;
import net.minecraft.client.gui.screens.options.OptionsScreen;
import net.minecraft.client.gui.screens.options.controls.KeyBindsScreen;
import net.minecraft.sounds.SoundSource;

/** Короткие настройки на одном экране. Это те же настройки игры, меняются сразу. */
final class SettingsScreen extends Screen {
	private final Screen back;
	private int top;

	SettingsScreen(Screen back) {
		super(Camp.say("Settings", "Настройки"));
		this.back = back;
	}

	@Override
	protected void init() {
		Options o = minecraft.options;
		List<OptionInstance<?>> list = List.of(
			o.getSoundSourceOptionInstance(SoundSource.MASTER), o.getSoundSourceOptionInstance(SoundSource.MUSIC),
			o.renderDistance(), o.gamma(),
			o.fov(), o.sensitivity(),
			o.guiScale(), o.fullscreen());
		top = Math.max(24, height / 2 - 76);
		int x = width / 2 - 155, y = top;
		for (int i = 0; i < list.size(); i++) addRenderableWidget(list.get(i).createButton(o, x + i % 2 * 160, y + i / 2 * 24, 150));
		y += 4 * 24 + 6;
		addRenderableWidget(Button.builder(Camp.say("Keys...", "Клавиши..."), b -> minecraft.gui.setScreen(new KeyBindsScreen(this, o))).bounds(x, y, 150, 20).build());
		addRenderableWidget(Button.builder(Camp.say("Language...", "Язык..."), b -> minecraft.gui.setScreen(new LanguageSelectScreen(this, o, minecraft.getLanguageManager()))).bounds(x + 160, y, 150, 20).build());
		y += 30;
		addRenderableWidget(Button.builder(Camp.say("All settings...", "Все настройки..."), b -> minecraft.gui.setScreen(new OptionsScreen(this, o))).bounds(x, y, 150, 20).build());
		addRenderableWidget(Button.builder(Camp.say("Done", "Готово"), b -> onClose()).bounds(x + 160, y, 150, 20).build());
	}

	@Override
	public void extractRenderState(GuiGraphicsExtractor g) {
		g.centeredText(font, title, width / 2, top - 15, 0xFFFFC067);
		super.extractRenderState(g);
	}

	@Override
	public void removed() {
		minecraft.options.save();
	}

	@Override
	public void onClose() {
		minecraft.gui.setScreen(back);
	}
}
