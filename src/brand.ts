const legacyPrefix = 'folio-';
const currentPrefix = 'doraread-';

export function migrateLegacyStorage(storage: Storage = window.localStorage) {
  const legacy: Array<[string, string]> = [];
  for (let index = 0; index < storage.length; index += 1) {
    const key = storage.key(index);
    if (key?.startsWith(legacyPrefix)) legacy.push([key, storage.getItem(key) ?? '']);
  }
  for (const [key, value] of legacy) {
    const next = currentPrefix + key.slice(legacyPrefix.length);
    if (storage.getItem(next) === null) storage.setItem(next, value);
  }
}

migrateLegacyStorage();
