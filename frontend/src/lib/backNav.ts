export type BackHandler = () => boolean;

const handlers: BackHandler[] = [];

export function registerBackHandler(handler: BackHandler): () => void {
  handlers.push(handler);
  return () => {
    const idx = handlers.lastIndexOf(handler);
    if (idx >= 0) {
      handlers.splice(idx, 1);
    }
  };
}

export function runRegisteredBackHandlers(): boolean {
  for (let i = handlers.length - 1; i >= 0; i--) {
    try {
      if (handlers[i]()) {
        return true;
      }
    } catch {
      // ignore handler errors and keep checking earlier handlers
    }
  }
  return false;
}
