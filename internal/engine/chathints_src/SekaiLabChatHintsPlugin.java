package io.github.mkkurisu.sekailabmc;

import org.bukkit.Bukkit;
import org.bukkit.entity.Player;
import org.bukkit.event.EventHandler;
import org.bukkit.event.Listener;
import org.bukkit.event.player.PlayerJoinEvent;
import org.bukkit.event.player.PlayerQuitEvent;
import org.bukkit.plugin.java.JavaPlugin;
import org.bukkit.scheduler.BukkitTask;

import java.io.File;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Collection;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;

public final class SekaiLabChatHintsPlugin extends JavaPlugin implements Listener {
    private static final List<String> PUBLIC_COMPLETIONS = List.of(
            "!reskin"
    );

    private static final List<String> OP_COMPLETIONS = List.of(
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
    );

    private final Set<UUID> grantedOpPlayers = ConcurrentHashMap.newKeySet();
    private final Set<UUID> grantedPublicPlayers = ConcurrentHashMap.newKeySet();
    private volatile Set<String> allowedNames = Set.of();
    private volatile boolean opHintsEnabled = true;
    private volatile long lastAllowedMtime = -1L;

    private Method addCompletionsMethod;
    private Method removeCompletionsMethod;
    private BukkitTask syncTask;

    @Override
    public void onEnable() {
        try {
            addCompletionsMethod = Player.class.getMethod("addCustomChatCompletions", Collection.class);
            removeCompletionsMethod = Player.class.getMethod("removeCustomChatCompletions", Collection.class);
        } catch (NoSuchMethodException e) {
            getLogger().info("Custom chat completions API unavailable on this server version; skipping client hints.");
            return;
        }

        reloadAllowed(true);
        getServer().getPluginManager().registerEvents(this, this);
        syncAllPlayers();
        syncTask = getServer().getScheduler().runTaskTimer(this, () -> {
            reloadAllowed(false);
            syncAllPlayers();
        }, 60L, 60L);
    }

    @Override
    public void onDisable() {
        if (syncTask != null) {
            syncTask.cancel();
            syncTask = null;
        }
        if (removeCompletionsMethod != null) {
            for (Player p : getServer().getOnlinePlayers()) {
                invokeQuiet(removeCompletionsMethod, p, OP_COMPLETIONS);
                invokeQuiet(removeCompletionsMethod, p, PUBLIC_COMPLETIONS);
            }
        }
        grantedOpPlayers.clear();
        grantedPublicPlayers.clear();
    }

    @EventHandler
    public void onPlayerJoin(PlayerJoinEvent event) {
        reloadAllowed(false);
        syncPlayer(event.getPlayer());
    }

    @EventHandler
    public void onPlayerQuit(PlayerQuitEvent event) {
        UUID uid = event.getPlayer().getUniqueId();
        grantedOpPlayers.remove(uid);
        grantedPublicPlayers.remove(uid);
    }

    private void syncAllPlayers() {
        for (Player p : Bukkit.getOnlinePlayers()) {
            syncPlayer(p);
        }
    }

    private void syncPlayer(Player p) {
        if (p == null || addCompletionsMethod == null) {
            return;
        }
        UUID uid = p.getUniqueId();
        if (grantedPublicPlayers.add(uid)) {
            invokeQuiet(addCompletionsMethod, p, PUBLIC_COMPLETIONS);
        }

        boolean shouldHaveOp = opHintsEnabled && (p.isOp() || isAllowed(p.getName()));
        if (shouldHaveOp) {
            if (grantedOpPlayers.add(uid)) {
                invokeQuiet(addCompletionsMethod, p, OP_COMPLETIONS);
            }
        } else {
            if (grantedOpPlayers.remove(uid) && removeCompletionsMethod != null) {
                invokeQuiet(removeCompletionsMethod, p, OP_COMPLETIONS);
            }
        }
    }

    private void invokeQuiet(Method m, Player p, List<String> items) {
        try {
            m.invoke(p, items);
        } catch (Throwable ignored) {
        }
    }

    private static String keyOf(String name) {
        if (name == null) return "";
        String clean = name.trim().toLowerCase(Locale.ROOT);
        if (clean.startsWith(".")) {
            return clean.substring(1);
        }
        return clean;
    }

    private boolean isAllowed(String name) {
        String k = keyOf(name);
        if (k.isEmpty()) return false;
        Set<String> set = allowedNames;
        return set.contains(k) || set.contains(name.trim().toLowerCase(Locale.ROOT));
    }

    private void reloadAllowed(boolean force) {
        File folder = getDataFolder();
        if (folder == null) return;
        File f = new File(folder, "allowed.txt");
        if (!f.exists()) {
            lastAllowedMtime = -1L;
            allowedNames = Set.of();
            opHintsEnabled = true;
            return;
        }
        long mtime = f.lastModified();
        if (!force && mtime == lastAllowedMtime) {
            return;
        }
        lastAllowedMtime = mtime;

        Set<String> next = new HashSet<>();
        boolean nextOpEnabled = true;
        try {
            List<String> lines = Files.readAllLines(f.toPath(), StandardCharsets.UTF_8);
            for (String line : lines) {
                String clean = line.trim();
                if (clean.isEmpty()) continue;
                if (clean.equalsIgnoreCase("# op-hints=disabled")) {
                    nextOpEnabled = false;
                    continue;
                }
                if (clean.startsWith("#")) continue;
                next.add(clean.toLowerCase(Locale.ROOT));
                next.add(keyOf(clean));
            }
        } catch (Throwable ignored) {
        }
        allowedNames = Set.copyOf(next);
        opHintsEnabled = nextOpEnabled;
    }
}
