import { ChevronDown } from 'lucide-react'
import type { ChatRoom, Thread } from './ChatDesk'
import { money } from './shared'
import type { Item, Quote, Result, State } from './types'
import './desk-changes.css'

type Props = { s: State; room: ChatRoom; thread?: Thread }
type Change = { name: string; description: string[] }

function quantity(item: Item) {
  return item.qty.toLocaleString('zh-CN') + ' ' + item.unit
}

// Use the two stored price snapshots. Recomputing from today's catalog would
// rewrite the original tier and can turn a dated price request into a promise.
function itemChanges(original: Quote, result: Result) {
  const before = new Map(original.items.map((item) => [item.productId, item]))
  const after = new Map(result.draft.items.map((item) => [item.productId, item]))
  const changes: Change[] = []
  for (const id of new Set([...before.keys(), ...after.keys()])) {
    const old = before.get(id)
    const next = after.get(id)
    if (!next && old) {
      changes.push({ name: old.name, description: ['移除 ' + quantity(old)] })
      continue
    }
    if (!next) continue
    if (old && (old.sku !== next.sku || old.unit !== next.unit)) return []
    const description: string[] = []
    if (!old) description.push('新增 ' + quantity(next))
    else if (old.qty !== next.qty) description.push(old.qty.toLocaleString('zh-CN') + ' → ' + quantity(next))

    const lookups = result.priceLookups?.filter((x) => x.sku === next.sku && x.unit === next.unit) || []
    if (lookups.some((x) => x.status !== 'matched' || x.price !== next.price)) {
      description.push('单价待核')
    } else if (old && (old.price !== next.price || old.standard !== next.standard)) {
      if (result.draft.questions?.length) description.push('单价待核')
      else {
        const range = (from: number, to: number) => money(from, true) + ' → ' + money(to, true)
        const sameTier = old.price === old.standard && next.price === next.standard
        if (old.standard !== next.standard && old.standard > 0 && next.standard > 0)
          description.push('阶梯价 ' + range(old.standard, next.standard))
        if (!sameTier && old.price !== next.price) description.push('单价 ' + range(old.price, next.price))
      }
    }
    if (description.length) changes.push({ name: next.name, description })
  }
  return changes
}

function comparison(s: State, room: ChatRoom, thread: Thread) {
  const result = thread.result
  if (
    !thread.selected ||
    !result ||
    result.comparison ||
    result.messageId !== thread.latest ||
    !['update', 'simulate'].includes(result.mode)
  )
    return
  const draft = result.draft
  if (draft.id !== thread.selected || draft.customerId !== room.customerId) return
  const source = s.quotes.find(
    (q) =>
      q.id === draft.id &&
      q.customerId === room.customerId &&
      q.version === draft.version &&
      q.revision === draft.revision
  )
  if (!source) return
  const rows = itemChanges(source, result)
  if (rows.length) return { source, rows }
}

export function DeskChanges({ s, room, thread }: Props) {
  if (!thread) return null
  const incoming = new Map(
    room.lines.filter((line) => !line.reply && line.messageId).map((line) => [line.messageId, line])
  )
  if (!incoming.has(thread.latest)) return null
  const diff = comparison(s, room, thread)
  // Thread.sources is the server's chronology, even for messages with
  // identical timestamps. A reply can share an ID with the incoming message.
  const ids = thread.sources || []
  const showSources = ids.length > 1 && ids.at(-1) === thread.latest && ids.every((id) => incoming.has(id))
  if (!diff && !showSources) return null
  return (
    <section className="desk-changes" aria-label="本轮核对">
      {diff && (
        <>
          <div className="desk-between">
            <h2>{thread.result?.mode === 'simulate' ? '试算差异' : '本次变更'}</h2>
            <a href={'#quote/' + diff.source.id}>
              {diff.source.id} · V{diff.source.version}
            </a>
          </div>
          <ul>
            {diff.rows.map((row, index) => (
              <li key={index}>
                <span>{row.name}</span>
                <div>
                  {row.description.map((text) => (
                    <span key={text} className={text === '单价待核' ? 'desk-warn' : undefined}>
                      {text}
                    </span>
                  ))}
                </div>
              </li>
            ))}
          </ul>
        </>
      )}
      {showSources && (
        <details key={thread.latest}>
          <summary>
            本轮来信 <small>{ids.length} 条</small>
            <ChevronDown size={15} aria-hidden />
          </summary>
          {ids.map((id, i) => {
            const line = incoming.get(id)!
            return (
              <a
                key={id}
                href={'#chats/' + room.id + '/' + id}
                title={line.text}
                aria-label={'定位第' + (i + 1) + '条来信，' + line.text}
              >
                <time dateTime={line.at} title={line.at.slice(0, 16).replace('T', ' ')}>
                  {line.at.slice(11, 16)}
                </time>
                <span>{line.text}</span>
              </a>
            )
          })}
        </details>
      )}
    </section>
  )
}
