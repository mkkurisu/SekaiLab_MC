package io.github.mkkurisu.sekailabmc;

import java.io.File;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.Collection;
import java.util.Collections;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.logging.Logger;

import org.bukkit.entity.Player;
import org.bukkit.event.EventHandler;
import org.bukkit.event.Listener;
import org.bukkit.event.player.PlayerJoinEvent;
import org.bukkit.event.player.PlayerQuitEvent;
import org.bukkit.plugin.java.JavaPlugin;
import org.bukkit.scheduler.BukkitTask;

/**
 * Registers OP-only chat autocomplete suggestions (!sekai, !durum, !yedek, !zaman, !saat, !hava, !kaydet)
 * on Paper/Purpur 1.19.3+ using Player#addCustomChatCompletions so non-OP players do not see admin hints.
 */
public final class SekaiLabChatHintsPlugin extends JavaPlugin implements Listener {

    private static final List<String> COMPLETIONS = Collections.unmodifiableList(Arrays.asList(
        "!sekai",
        "!durum",
        "!yedek",
        "!zaman",
        "!saat",
        "!saat sabah",
        "!saat ogle",
        "!saat aksam",
        "!saat gece",
        "!hava",
        "!hava acik",
        "!hava yagmur",
        "!hava firtina",
        "!kaydet",
        "!status",
        "!backup",
        "!worldline",
        "!time",
        "!weather",
        "!save"
    ));

    private Method addCompletionsMethod;
    private Method removeCompletionsMethod;
    private final Set<String> grantedPlayers = ConcurrentHashMap.newKeySet();
    private volatile Set<String> allowedNames = Collections.emptySet();
    private volatile long lastAllowedMtime = -1L;
    private BukkitTask syncTask;

    @Override
    public void onEnable() {
        try {
            addCompletionsMethod = Player.class.getMethod("addCustomChatCompletions", Collection.class);
            removeCompletionsMethod = Player.class.getMethod("removeCustomChatCompletions", Collection.class);
        } catch (NoSuchMethodException ex) {
            Logger log = getLogger();
            if (log != null) {
                log.info("Custom chat completions API unavailable on this server version; skipping client hints.");
            }
            return;
        }

        File dir = getDataFolder();
        if (dir != null && !dir.exists()) {
            //noinspection ResultOfMethodCallIgnored
            dir.mkdirs();
        }
        reloadAllowed(true);

        getServer().getPluginManager().registerEvents(this, this);
        syncAllPlayers();
        syncTask = getServer().getScheduler().runTaskTimer(this, this::syncAllPlayers, 40L, 100L);
    }

    @Override
    public void onDisable() {
        if (syncTask != null) {
            syncTask.cancel();
            syncTask = null;
        }
        if (removeCompletionsMethod != null && getServer() != null) {
            for (Player p : getServer().getOnlinePlayers()) {
                if (grantedPlayers.remove(keyOf(p.getName()))) {
                    invokeQuiet(removeCompletionsMethod, p);
                }
            }
        }
        grantedPlayers.clear();
    }

    @EventHandler
    public void onPlayerJoin(PlayerJoinEvent event) {
        if (event == null || event.getPlayer() == null) {
            return;
        }
        reloadAllowed(false);
        Player p = event.getPlayer();
        grantedPlayers.remove(keyOf(p.getName()));
        syncPlayer(p);
    }

    @EventHandler
    public void onPlayerQuit(PlayerQuitEvent event) {
        if (event == null || event.getPlayer() == null) {
            return;
        }
        grantedPlayers.remove(keyOf(event.getPlayer().getName()));
    }

    private void syncAllPlayers() {
        reloadAllowed(false);
        if (getServer() == null) {
            return;
        }
        for (Player p : getServer().getOnlinePlayers()) {
            syncPlayer(p);
        }
    }

    private void syncPlayer(Player player) {
        if (player == null || addCompletionsMethod == null) {
            return;
        }
        String key = keyOf(player.getName());
        boolean authorized = player.isOp() || isAllowed(player.getName());
        if (authorized) {
            if (grantedPlayers.add(key)) {
                invokeQuiet(addCompletionsMethod, player);
            }
        } else if (grantedPlayers.remove(key)) {
            invokeQuiet(removeCompletionsMethod, player);
        }
    }

    private boolean isAllowed(String name) {
        if (name == null || name.isEmpty()) {
            return false;
        }
        String norm = keyOf(name);
        if (allowedNames.contains(norm)) {
            return true;
        }
        if (norm.startsWith(".")) {
            return allowedNames.contains(norm.substring(1));
        }
        return false;
    }

    private static String keyOf(String name) {
        return name == null ? "" : name.trim().toLowerCase(Locale.ROOT);
    }

    private void reloadAllowed(boolean force) {
        File dir = getDataFolder();
        if (dir == null) {
            return;
        }
        File file = new File(dir, "allowed.txt");
        if (!file.exists()) {
            if (lastAllowedMtime != 0L) {
                lastAllowedMtime = 0L;
                allowedNames = Collections.emptySet();
            }
            return;
        }
        long mtime = file.lastModified();
        if (!force && mtime == lastAllowedMtime) {
            return;
        }
        lastAllowedMtime = mtime;
        try {
            List<String> lines = Files.readAllLines(file.toPath(), StandardCharsets.UTF_8);
            Set<String> next = new HashSet<>();
            for (String line : lines) {
                String trimmed = keyOf(line);
                if (!trimmed.isEmpty() && !trimmed.startsWith("#")) {
                    next.add(trimmed);
                }
            }
            allowedNames = Collections.unmodifiableSet(next);
        } catch (Exception ignored) {
        }
    }

    private static void invokeQuiet(Method method, Player player) {
        if (method == null || player == null) {
            return;
        }
        try {
            method.invoke(player, COMPLETIONS);
        } catch (Exception ignored) {
        }
    }
}
