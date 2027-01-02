package lancamp.mixin;

import lancamp.Camp;
import net.minecraft.client.gui.Gui;
import net.minecraft.client.gui.screens.Screen;
import org.spongepowered.asm.mixin.Mixin;
import org.spongepowered.asm.mixin.injection.At;
import org.spongepowered.asm.mixin.injection.ModifyVariable;

/** Единственное вмешательство в игру: все экраны открываются здесь, и некоторые мы подменяем. */
@Mixin(Gui.class)
abstract class GuiMixin {
	@ModifyVariable(method = "setScreen", at = @At("HEAD"), argsOnly = true)
	private Screen lancamp$swap(Screen screen) {
		return Camp.swap(screen);
	}
}
