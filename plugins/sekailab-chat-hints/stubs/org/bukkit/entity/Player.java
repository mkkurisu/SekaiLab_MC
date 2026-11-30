package org.bukkit.entity;
import java.util.Collection;
public interface Player {
    String getName();
    boolean isOp();
    void addCustomChatCompletions(Collection<String> completions);
    void removeCustomChatCompletions(Collection<String> completions);
}
