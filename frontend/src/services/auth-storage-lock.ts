// Copyright 2026 The Crater Project Team, RAIDS-Lab

export class AuthStorageUnavailable extends Error {}

// A readwrite transaction on one origin-wide store serializes the synchronous
// compare-and-replace in localStorage, including on non-HTTPS installations.
// The coordination database never contains credentials.
export async function withAuthStorageLock<T>(update: () => T): Promise<T> {
  const db = await new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open('crater-auth-coordination', 1)
    request.onupgradeneeded = () => request.result.createObjectStore('session')
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error)
  }).catch((cause: unknown) => {
    throw Object.assign(new AuthStorageUnavailable('Cannot access browser session storage'), {
      cause,
    })
  })
  try {
    return await new Promise<T>((resolve, reject) => {
      const transaction = db.transaction('session', 'readwrite')
      let result: T
      const request = transaction.objectStore('session').get('owner')
      request.onsuccess = () => {
        try {
          result = update()
        } catch (error) {
          reject(error)
          transaction.abort()
        }
      }
      transaction.oncomplete = () => resolve(result)
      transaction.onabort = () =>
        reject(transaction.error ?? new DOMException('Session update aborted', 'AbortError'))
    })
  } finally {
    db.close()
  }
}
