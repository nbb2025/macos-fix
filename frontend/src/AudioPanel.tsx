import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Activity,
  AudioLines,
  ChevronDown,
  CircleAlert,
  CircleCheck,
  Cpu,
  LoaderCircle,
  Play,
  RefreshCw,
  Volume2,
  Wrench,
} from 'lucide-react'
import { AudioService as API } from '../bindings/github.com/nbb2025/macos-fix'
import type {
  Bucket,
  Finding,
  Report,
  Result,
} from '../bindings/github.com/nbb2025/macos-fix/internal/audio/models'

const timeFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const minuteFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})
const numberFormat = new Intl.NumberFormat('zh-CN')
const timeLabel = (value: string) => (value ? timeFormat.format(new Date(value)) : '—')

function Timeline({ buckets }: { buckets: Bucket[] }) {
  if (!buckets.length) return null
  const max = Math.max(1, ...buckets.map((bucket) => bucket.count))
  return (
    <div className="audio-timeline">
      <div className="audio-timeline-bars" role="list" aria-label="各分钟音频超时记录">
        {buckets.map((bucket) => {
          const label = `${minuteFormat.format(new Date(bucket.at))} · ${numberFormat.format(bucket.count)} 条`
          return (
            <div
              key={bucket.at}
              role="listitem"
              aria-label={label}
              className="audio-bar-slot"
              title={label}
            >
              <span
                style={{ height: `${Math.max(3, (bucket.count / max) * 100)}%` }}
                data-has-events={bucket.count > 0}
              />
            </div>
          )
        })}
      </div>
      <div className="audio-timeline-labels" aria-hidden="true">
        <span>{minuteFormat.format(new Date(buckets[0].at))}</span>
        <span>{minuteFormat.format(new Date(buckets[buckets.length - 1].at))}</span>
      </div>
    </div>
  )
}

function FindingCard({ finding }: { finding: Finding }) {
  return (
    <div className="audio-finding">
      <div className="audio-finding-title">
        <strong>{finding.title}</strong>
        <span className={`audio-pill ${finding.state}`}>
          {finding.state === 'active'
            ? '仍在输出'
            : finding.state === 'ended'
              ? '已结束'
              : '日志记录'}
        </span>
      </div>
      <p>{finding.reason}</p>
      <dl className="audio-facts">
        <div>
          <dt>线程</dt>
          <dd>
            <code>{finding.thread}</code>
          </dd>
        </div>
        <div>
          <dt>进程</dt>
          <dd>
            <code>PID {finding.pid}</code>
          </dd>
        </div>
        <div>
          <dt>超时</dt>
          <dd>{numberFormat.format(finding.overloads)} 条</dd>
        </div>
        <div>
          <dt>最后一次</dt>
          <dd>{timeLabel(finding.lastAt)}</dd>
        </div>
      </dl>
      <p className="audio-route">
        <code>{finding.route}</code>
        {finding.startedAt && ` · ${timeLabel(finding.startedAt)} 开始`}
        {finding.endedAt && ` · ${timeLabel(finding.endedAt)} 结束`}
      </p>
    </div>
  )
}

export default function AudioPanel({ active }: { active: boolean }) {
  const [report, setReport] = useState<Report | null>(null)
  const [result, setResult] = useState<Result | null>(null)
  const [operation, setOperation] = useState<'scan' | 'fix' | 'play' | null>(null)
  const [error, setError] = useState('')
  const [listened, setListened] = useState(false)
  const [feedback, setFeedback] = useState<'normal' | 'issue' | null>(null)
  const running = useRef(false)
  const initialized = useRef(false)

  const scan = useCallback(async () => {
    if (running.current) return
    running.current = true
    setOperation('scan')
    setReport(null)
    setError('')
    setResult(null)
    setFeedback(null)
    setListened(false)
    try {
      setReport(await API.Inspect())
    } catch (cause) {
      setReport(null)
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      running.current = false
      setOperation(null)
    }
  }, [])

  useEffect(() => {
    if (!active) return
    if (!initialized.current) {
      initialized.current = true
      void scan()
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.metaKey && event.key.toLowerCase() === 'r') {
        event.preventDefault()
        void scan()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [active, scan])

  const fix = async () => {
    if (running.current || !report?.action) return
    running.current = true
    setOperation('fix')
    setError('')
    setResult(null)
    setFeedback(null)
    setListened(false)
    try {
      const outcome = await API.Fix(report.action.id)
      setReport(outcome.report)
      setResult(outcome)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      running.current = false
      setOperation(null)
    }
  }

  const play = async () => {
    if (running.current) return
    running.current = true
    setOperation('play')
    setError('')
    setFeedback(null)
    try {
      await API.PlayTestSound()
      setListened(true)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      running.current = false
      setOperation(null)
    }
  }

  const clients = report?.clients ?? []
  const findings = report?.findings ?? []
  const good = feedback === 'normal' || Boolean(result?.verified)
  const status =
    feedback === 'normal'
      ? '你已确认播放正常'
      : result?.verified
        ? '本轮修复已通过日志复查'
        : report?.title || (operation === 'scan' ? '正在诊断扬声器' : '等待诊断')
  const statusDetail =
    feedback === 'normal'
      ? '已记录本次试听结果。'
      : result?.verified
        ? result.message
        : report?.detail || '核对音频进程和超时记录时，如需查找较早启动的模拟器线程，可能要等几十秒。'
  const StatusIcon =
    good || report?.status === 'quiet'
      ? CircleCheck
      : report?.status === 'identified' || report?.status === 'suspected'
        ? CircleAlert
        : AudioLines

  return (
    <div className="audio-feature">
      <header className="page-header">
        <div>
          <h1>扬声器修复</h1>
          <p className="audio-subtitle">定位杂音、断续与爆音的来源</p>
        </div>
        <button className="button secondary" onClick={() => void scan()} disabled={!!operation}>
          <RefreshCw size={16} className={operation === 'scan' ? 'spin' : ''} />
          {operation === 'scan' ? '正在诊断' : '重新诊断'}
          <kbd>⌘ R</kbd>
        </button>
      </header>

      <section
        className={`audio-status ${report?.status ?? ''} ${good ? 'audio-status-good' : ''}`}
        aria-live="polite"
      >
        <span className="audio-status-icon">
          <StatusIcon size={27} />
        </span>
        <div className="audio-status-copy">
          <h2>{status}</h2>
          <p>{statusDetail}</p>
          {report?.action && <p className="audio-action-detail">{report.action.detail}</p>}
        </div>
        {report?.action && (
          <button className="button primary" onClick={() => void fix()} disabled={!!operation}>
            {operation === 'fix' ? (
              <LoaderCircle size={16} className="spin" />
            ) : (
              <Wrench size={16} />
            )}
            {operation === 'fix' ? '修复并复查中' : report.action.label}
          </button>
        )}
      </section>

      {error && (
        <p className="audio-feedback error" role="alert">
          <CircleAlert size={16} />
          {error}
        </p>
      )}
      {operation === 'fix' && (
        <p className="audio-feedback" role="status">
          <LoaderCircle size={16} className="spin" />
          核对目标进程，执行后重新采样日志。
        </p>
      )}
      {result && !result.verified && (
        <p className={`audio-feedback ${result.status === 'failed' ? 'error' : ''}`} role="status">
          <CircleAlert size={16} />
          {result.message}
        </p>
      )}
      {result && result.overloads >= 0 && (
        <p className="audio-recheck">
          修复后观察 {result.windowSeconds} 秒 · {result.overloads} 条新超时
        </p>
      )}

      <div className="audio-metrics">
        <section className="panel audio-metric">
          <span>
            <Volume2 size={16} /> 当前输出
          </span>
          <strong>{report?.outputAvailable ? report.output.name : '—'}</strong>
          <p>
            {report?.outputAvailable
              ? [
                  report.output.transport,
                  report.output.sampleRate > 0 ? `${report.output.sampleRate / 1000} kHz` : '',
                  report.output.mute === 'on' ? '静音' : '',
                ]
                  .filter(Boolean)
                  .join(' · ')
              : '等待设备状态'}
          </p>
        </section>
        <section className="panel audio-metric">
          <span>
            <Activity size={16} /> 最近 10 分钟的超时
          </span>
          <strong>{report?.logsAvailable ? numberFormat.format(report.overloads) : '—'}</strong>
          <p>
            {report?.lastOverload
              ? `最后一次 ${timeLabel(report.lastOverload)}`
              : '来自 Core Audio 日志'}
          </p>
        </section>
        <section className="panel audio-metric">
          <span>
            <Cpu size={16} /> 活动输出进程
          </span>
          <strong>
            {report?.clientsAvailable ? clients.filter((client) => client.output).length : '—'}
          </strong>
          <p>{report && !report.clientsAvailable ? '系统未提供进程列表' : '正在向音频系统输出'}</p>
        </section>
      </div>

      <section className="panel audio-evidence">
        <div className="panel-title">
          <Activity size={18} />
          <h2>如何判断</h2>
        </div>
        <p className="audio-evidence-intro">
          先核对输出设备，再按线程关联超时记录。找到对应的进程后，检查它是否还在输出音频。
        </p>
        {findings.length > 0 && (
          <div className="audio-findings">
            {findings.map((finding) => (
              <FindingCard finding={finding} key={`${finding.thread}-${finding.startedAt}`} />
            ))}
          </div>
        )}
        {report && report.unattributed > 0 && (
          <p className="audio-unattributed">
            {numberFormat.format(report.unattributed)} 条超时尚未对应到具体进程。
          </p>
        )}
        {report?.logsAvailable && <Timeline buckets={report.timeline ?? []} />}
        <details className="audio-details">
          <summary>
            应用与音频进程 <ChevronDown size={15} />
          </summary>
          {(report?.apps ?? []).map((app) => (
            <div className="audio-process-row" key={app.name}>
              <strong>{app.name}</strong>
              <span>{app.detail}</span>
            </div>
          ))}
          {clients.map((client) => (
            <div className="audio-process-row" key={client.pid}>
              <strong>{client.name || client.bundleId || '音频客户端'}</strong>
              <span>
                {[client.input ? '输入' : '', client.output ? '输出' : '', `PID ${client.pid}`]
                  .filter(Boolean)
                  .join(' · ')}
              </span>
            </div>
          ))}
          {!report && <p className="muted">等待诊断结果。</p>}
        </details>
      </section>

      <section className="panel audio-listen">
        <div>
          <h2>试听复测</h2>
          <p>播放测试音，或重播刚才有杂音的内容。</p>
          {feedback === 'issue' && (
            <p className="audio-listen-warning">请保持问题声音在播放，再点「重新诊断」。</p>
          )}
        </div>
        <div className="audio-listen-controls">
          <button className="button secondary" onClick={() => void play()} disabled={!!operation}>
            {operation === 'play' ? (
              <LoaderCircle size={15} className="spin" />
            ) : (
              <Play size={15} />
            )}
            {operation === 'play' ? '正在播放' : '播放测试音'}
          </button>
          {(listened || result) && (
            <div className="audio-listen-choices" role="group" aria-label="试听结果">
              <button
                className="text-button"
                onClick={() => setFeedback('normal')}
                disabled={!!operation}
              >
                声音正常
              </button>
              <button
                className="text-button"
                onClick={() => setFeedback('issue')}
                disabled={!!operation}
              >
                仍有杂音
              </button>
            </div>
          )}
        </div>
      </section>
      <footer className="page-footer">
        <span>系统日志与设备状态</span>
        <span>上次诊断 {report ? timeLabel(report.at) : '—'}</span>
      </footer>
    </div>
  )
}
