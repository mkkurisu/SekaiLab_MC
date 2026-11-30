package org.bukkit.plugin.java;
import java.io.File;
import java.util.logging.Logger;
import org.bukkit.Server;
import org.bukkit.plugin.Plugin;
public abstract class JavaPlugin implements Plugin {
    public void onEnable() {}
    public void onDisable() {}
    public Server getServer() { return null; }
    public File getDataFolder() { return null; }
    public Logger getLogger() { return null; }
}
