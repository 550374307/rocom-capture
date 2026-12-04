import React from 'react'

// ErrorBoundary 兜住渲染期异常，避免单个页面出错就整站白屏。
//
// 为什么需要：main.jsx 直接 createRoot().render()，没有任何错误边界 ——
// 任一页面在渲染期抛错（例如后端少了个字段导致 undefined.xxx），
// React 会卸载整棵树，用户看到的就是纯白页，连导航都没了。
// 有了它，出错页显示可读的错误 + 重试按钮，其它页面仍能正常切换。
export default class ErrorBoundary extends React.Component {
  constructor(props) {
    super(props)
    this.state = { err: null }
  }

  static getDerivedStateFromError(err) {
    return { err }
  }

  componentDidCatch(err, info) {
    // 保留到 console，便于用户回报时直接复制
    console.error('[ErrorBoundary]', err, info && info.componentStack)
  }

  componentDidUpdate(prevProps) {
    // 路由变化时自动清除错误：用户切到别的页面应该能继续用
    if (this.state.err && prevProps.resetKey !== this.props.resetKey) {
      this.setState({ err: null })
    }
  }

  render() {
    const { err } = this.state
    if (!err) return this.props.children
    return (
      <div style={{ padding: '32px 24px', maxWidth: 720, margin: '0 auto', lineHeight: 1.7 }}>
        <h2 style={{ margin: '0 0 12px', fontSize: 18 }}>这个页面出错了</h2>
        <p style={{ margin: '0 0 12px', color: 'var(--muted, #888)' }}>
          其它页面仍可正常使用。下面是错误详情，反馈时可以整段复制。
        </p>
        <pre style={{
          background: 'var(--panel, #1b1b1f)', border: '1px solid var(--line, #333)',
          borderRadius: 6, padding: 12, overflow: 'auto', fontSize: 12, maxHeight: 320,
        }}>{String(err && (err.stack || err.message || err))}</pre>
        <button
          onClick={() => this.setState({ err: null })}
          style={{
            marginTop: 12, padding: '6px 16px', borderRadius: 6, cursor: 'pointer',
            border: '1px solid var(--line, #333)', background: 'transparent',
            color: 'inherit', fontSize: 13,
          }}
        >重试</button>
      </div>
    )
  }
}
