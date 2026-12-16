// Web storage and document.cookie for the tests, recording every write, so
// a test can prove that no token is ever written to them.

export interface StorageWrite {
  area: 'localStorage' | 'sessionStorage' | 'cookie';
  key: string;
  value: string;
}

export const writes: StorageWrite[] = [];

function recordingStorage(area: StorageWrite['area']): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    clear: () => items.clear(),
    getItem: (key: string) => items.get(key) ?? null,
    key: (index: number) => Array.from(items.keys())[index] ?? null,
    removeItem: (key: string) => {
      items.delete(key);
    },
    setItem: (key: string, value: string) => {
      writes.push({ area, key, value: String(value) });
      items.set(key, String(value));
    },
  };
}

export function installRecordingStorage(): void {
  for (const area of ['localStorage', 'sessionStorage'] as const) {
    const storage = recordingStorage(area);
    Object.defineProperty(globalThis, area, {
      value: storage,
      configurable: true,
    });
    Object.defineProperty(window, area, { value: storage, configurable: true });
  }
  const cookie = Object.getOwnPropertyDescriptor(Document.prototype, 'cookie');
  Object.defineProperty(document, 'cookie', {
    configurable: true,
    get: () => cookie?.get?.call(document) ?? '',
    set: (value: string) => {
      writes.push({ area: 'cookie', key: '', value: String(value) });
      cookie?.set?.call(document, value);
    },
  });
}

/** Forgets the storage of the last test, and its record. */
export function resetStorage(): void {
  window.localStorage.clear();
  window.sessionStorage.clear();
  writes.length = 0;
}

/**
 * The writes that hold any of the tokens, or anything shaped like a JWT
 * ("eyJ", a base64url JSON object), which every token of these tests is.
 */
export function tokenWrites(tokens: string[] = []): StorageWrite[] {
  return writes.filter(
    (write) =>
      write.value.includes('eyJ') ||
      tokens.some((token) => token && write.value.includes(token)),
  );
}
