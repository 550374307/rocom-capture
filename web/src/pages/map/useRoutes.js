import { useState, useEffect, useCallback, useContext } from 'react'
import { AccountContext } from '../../context'

// 跑图路线(二开新增)。
//
// 交互:点「画路线」进入编辑态 → 点击地图按顺序落点 → 保存成命名路线。
// 已保存的路线平时以淡色折线显示,可点开列表选择/分享/删除。
//
// 坐标用世界坐标(x/y)存,渲染时借用 API 返回的 u/v 比例(底图归一化)。
// 但路线点存的是世界坐标,渲染需要投影——因此保存点时同时记下当时的 u/v 作为
// 「渲染缓存」,真正的导航用 x/y(见 /api/script/route)。

const API = '/api/routes'

function qs(account, scene) {
  const p = new URLSearchParams()
  if (account) p.set('account', account)
  if (scene) p.set('scene', scene)
  return p.toString()
}

export function useRoutes(account, sceneResId) {
  const [list, setList] = useState([])
  const [editing, setEditing] = useState(false)   // 编辑态:点击地图落点
  const [points, setPoints] = useState([])        // 编辑中的点 [{x,y,z,u,v,note}]
  const [open, setOpen] = useState(false)         // 面板展开
  const [activeId, setActiveId] = useState(null)  // 当前高亮的已存路线
  const [err, setErr] = useState('')

  const reload = useCallback(() => {
    if (!account) return
    fetch(`${API}?${qs(account, sceneResId)}`)
      .then((r) => r.json())
      .then((v) => setList(Array.isArray(v) ? v : []))
      .catch((e) => setErr(String(e)))
  }, [account, sceneResId])

  useEffect(reload, [reload])

  // 编辑态点地图:追加一个点(u/v 用于渲染,x/y 用于导航)
  const addPoint = useCallback((p) => {
    setPoints((prev) => [...prev, p])
  }, [])

  const undo = useCallback(() => setPoints((p) => p.slice(0, -1)), [])
  const clear = useCallback(() => setPoints([]), [])

  const save = useCallback((name) => {
    if (!account || points.length === 0) return Promise.resolve(null)
    const body = {
      name: name || `路线 ${list.length + 1}`,
      sceneResId: sceneResId || 0,
      kind: 'mixed',
      points: points.map((p) => ({
        x: Math.round(p.x), y: Math.round(p.y), z: Math.round(p.z || 0), note: p.note || '',
      })),
    }
    return fetch(API + '?account=' + encodeURIComponent(account), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
      .then((r) => r.json())
      .then((v) => { setPoints([]); setEditing(false); reload(); return v })
      .catch((e) => { setErr(String(e)); return null })
  }, [account, points, sceneResId, list.length, reload])

  const remove = useCallback((id) => {
    fetch(`${API}/${id}?account=${encodeURIComponent(account)}`, { method: 'DELETE' })
      .then(() => reload())
      .catch((e) => setErr(String(e)))
  }, [account, reload])

  const share = useCallback((id, enable) => {
    return fetch(`${API}/${id}/share?account=${encodeURIComponent(account)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ enable }),
    })
      .then((r) => r.json())
      .then((v) => { reload(); return v })
      .catch((e) => { setErr(String(e)); return null })
  }, [account, reload])

  const importCode = useCallback((code) => {
    return fetch(`${API}/import?account=${encodeURIComponent(account)}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    })
      .then((r) => r.json())
      .then((v) => { reload(); return v })
      .catch((e) => { setErr(String(e)); return null })
  }, [account, reload])

  return {
    list, editing, points, open, activeId, err,
    setOpen, setEditing, setActiveId, addPoint, undo, clear, save, remove, share, importCode, reload,
  }
}
