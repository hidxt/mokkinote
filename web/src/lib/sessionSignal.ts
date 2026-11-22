type AbortListener = () => void;

let currentController = new AbortController();
const listeners = new Set<AbortListener>();
const trackedBlobUrls = new Set<string>();

export function getPrivateSessionSignal(): AbortSignal {
  return currentController.signal;
}

export function isPrivateSessionAborted(): boolean {
  return currentController.signal.aborted;
}

export function subscribePrivateSessionAbort(listener: AbortListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function registerObjectUrl(url: string): string {
  trackedBlobUrls.add(url);
  return url;
}

export function revokeObjectUrl(url: string): void {
  if (trackedBlobUrls.delete(url)) {
    URL.revokeObjectURL(url);
  }
}

export function revokeAllObjectUrls(): void {
  for (const url of trackedBlobUrls) {
    try {
      URL.revokeObjectURL(url);
    } catch {
      // Ignore already revoked URLs
    }
  }
  trackedBlobUrls.clear();
}

/**
 * Synchronously invalidates the active private session before any logout network await.
 * Aborts all in-flight private requests, revokes object URLs, and notifies listeners.
 */
export function abortPrivateSession(): void {
  if (!currentController.signal.aborted) {
    currentController.abort(new DOMException("Private session invalidated", "AbortError"));
  }
  revokeAllObjectUrls();
  for (const listener of listeners) {
    try {
      listener();
    } catch {
      // Isolate subscriber errors during teardown
    }
  }
}

/**
 * Starts a fresh private session signal after login or bootstrap authentication succeeds.
 */
export function resetPrivateSession(): AbortSignal {
  if (currentController.signal.aborted) {
    currentController = new AbortController();
  }
  return currentController.signal;
}
