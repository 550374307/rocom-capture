// 点位库本地缓存（IndexedDB）。
//
// 为什么需要：
//   点位库 1.34MB（13710 个点位），每次打开地图页都拉一遍太浪费。
//   静态库内容几乎不变，本地缓存 + 版本号校验是最优解。
//
// 设计：
//   - 打开时先读缓存，立刻渲染（0 延迟）
//   - 后台请求 /api/world/groups 拿版本/数量，与缓存比对
//   - 不一致才重新拉取，并覆盖缓存
//   - 缓存有效期 7 天，过期主动刷新

const DB_NAME = 'roco-map-cache'
const DB_VER = 1
const STORE = 'worldlib'
const TTL_MS = 7 * 24 * 3600 * 1000

let dbPromise = null

function openDB() {
  if (dbPromise) return dbPromise
  dbPromise = new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, DB_VER)
    req.onupgradeneeded = () => {
      const db = req.result
      if (!db.objectStoreNames.contains(STORE)) db.createObjectStore(STORE)
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
  return dbPromise
}

async function idbGet(key) {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE, 'readonly')
    const req = tx.objectStore(STORE).get(key)
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function idbSet(key, val) {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE, 'readwrite')
    tx.objectStore(STORE).put(val, key)
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
}

export async function getCachedGroups() {
  try {
    const rec = await idbGet('groups')
    if (!rec || !rec.at) return null
    const age = Date.now() - rec.at
    return { data: rec.data, stale: age > TTL_MS, age }
  } catch { return null }
}

export async function setCachedGroups(data) {
  try { await idbSet('groups', { data, at: Date.now() }) } catch {}
}

export async function getCachedGroup(name) {
  try {
    const rec = await idbGet('g:' + name)
    if (!rec || !rec.at) return null
    const age = Date.now() - rec.at
    return { data: rec.data, stale: age > TTL_MS, age }
  } catch { return null }
}

export async function setCachedGroup(name, points) {
  try { await idbSet('g:' + name, { data: points, at: Date.now() }) } catch {}
}

export async function clearCache() {
  try {
    const db = await openDB()
    const tx = db.transaction(STORE, 'readwrite')
    tx.objectStore(STORE).clear()
  } catch {}
}
