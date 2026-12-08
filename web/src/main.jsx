import React from 'react'
import { createRoot } from 'react-dom/client'
import { HashRouter, Routes, Route, Navigate, useLocation } from 'react-router-dom'
import ErrorBoundary from './ErrorBoundary'
import App from './App'
import PetList from './pages/pet-list/PetList'
import Events from './pages/events/Events'
import PetDetail from './pages/PetDetail'
import MapPage from './pages/map/MapPage'
import EggList from './pages/eggs/EggList'
import Battles from './pages/battles/Battles'
import Online from './pages/Online'
import Natures from './pages/Natures'
import Bag from './pages/bag/Bag'
import Character from './pages/char/Character'
import PatrolPage from './pages/patrol/PatrolPage'
import { probePets } from './pets'
// 样式按「基础 → 壳 → 共用面板/部件 → 各页」顺序引入(同名选择器的层叠顺序有意义)。
import './styles/base.css'
import './styles/shell.css'
import './styles/panel.css'
import './styles/pet.css'
import './styles/list.css'
import './styles/events.css'
import './styles/eggs.css'
import './styles/detail.css'
import './styles/map.css'
import './styles/battles.css'
import './styles/online.css'
import './styles/natures.css'
import './styles/route.css'
import './styles/gatherlib.css'
import './styles/terrain3d.css'
import './styles/bag.css'
import './styles/gather.css'
import './styles/explore.css'
import './styles/char.css'
import './styles/patrol.css'

// 页面打开时探一次本机桌宠(色卡据此决定唤起桌宠预览还是跳 rkpet,见 pets.js)。
probePets()

// Boundary 随路由变化重置错误：切页后不该还停在上一页的错误上。
function Boundary({ children }) {
  const loc = useLocation()
  return <ErrorBoundary resetKey={loc.pathname}>{children}</ErrorBoundary>
}

createRoot(document.getElementById('root')).render(
  <React.StrictMode>
    <HashRouter>
      <Boundary>
      <Routes>
        <Route element={<App />}>
          <Route index element={<Navigate to="/pets" replace />} />
          <Route path="pets" element={<PetList />} />
          <Route path="pets/:gid" element={<PetDetail />} />
          <Route path="events" element={<Events />} />
          <Route path="eggs" element={<EggList />} />
          <Route path="map" element={<MapPage />} />
          <Route path="battles" element={<Battles />} />
          <Route path="online" element={<Online />} />
          <Route path="natures" element={<Natures />} />
          <Route path="bag" element={<Bag />} />
          <Route path="char" element={<Character />} />
          <Route path="patrol" element={<PatrolPage />} />
        </Route>
      </Routes>
      </Boundary>
    </HashRouter>
  </React.StrictMode>
)
