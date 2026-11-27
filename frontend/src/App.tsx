import { useState } from 'react'
import { ClipboardCheck, ShieldCheck, Volume2 } from 'lucide-react'
import { version } from '../package.json'
import appIcon from '../../build/appicon.svg?inline'
import AudioPanel from './AudioPanel'
import ClipboardPanel from './ClipboardPanel'
import './style.css'
import './audio.css'

export default function App() {
  const [feature, setFeature] = useState<'audio' | 'clipboard'>('audio')
  const [clipboardOpened, setClipboardOpened] = useState(false)

  return (
    <div className="app-shell">
      <div className="window-bar">
        <span>{feature === 'audio' ? '扬声器' : '通用剪贴板'}</span>
      </div>
      <aside className="sidebar">
        <div className="brand">
          <img className="brand-logo" src={appIcon} alt="" />
          <strong>macOS Fix</strong>
        </div>
        <nav className="feature-nav" aria-label="修复功能">
          <button
            className={feature === 'audio' ? 'active' : ''}
            aria-current={feature === 'audio' ? 'page' : undefined}
            onClick={() => setFeature('audio')}
          >
            <Volume2 size={18} /> 扬声器修复
          </button>
          <button
            className={feature === 'clipboard' ? 'active' : ''}
            aria-current={feature === 'clipboard' ? 'page' : undefined}
            onClick={() => {
              setClipboardOpened(true)
              setFeature('clipboard')
            }}
          >
            <ClipboardCheck size={18} /> 通用剪贴板
          </button>
        </nav>
        <div className="sidebar-bottom">
          <div className="local-note">
            <ShieldCheck size={16} /> 本机运行
          </div>
          <small>版本 {version}</small>
        </div>
      </aside>
      <main className="main-area">
        <section hidden={feature !== 'audio'} aria-label="扬声器修复">
          <AudioPanel active={feature === 'audio'} />
        </section>
        {clipboardOpened && (
          <section hidden={feature !== 'clipboard'} aria-label="通用剪贴板修复">
            <ClipboardPanel active={feature === 'clipboard'} />
          </section>
        )}
      </main>
    </div>
  )
}
