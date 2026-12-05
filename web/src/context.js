import { createContext } from 'react'

// AccountContext 提供当前选中账号(玩家 user_id key),供各页对 SSE 按账号过滤。
export const AccountContext = createContext('')

// AccountSwitchContext 提供「切换账号」回调(App.switchAccount)。角色页的账号条点一下就该
// 切全局账号,与顶栏下拉走同一条路——两处各自 setState 的话,顶栏与页面必然对不上。
export const AccountSwitchContext = createContext(() => {})

// IconsContext 提供全局固定图标(六维属性小图 + 异色/炫彩/污染标记图);App 启动拉一次。
export const IconsContext = createContext({ stat: {} })
