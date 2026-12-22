import { useState } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown, Gauge, Cpu } from 'lucide-react'
import { Modal } from './shared'
import ModelSettings, { type Selection, type Provider, efforts, allowedEfforts } from './ModelSettings'
import type { State } from './types'
import './model-picker.css'

export type ModelRoute = { mode: 'local' | 'direct' | 'auto'; base?: Selection; target?: Selection }
export function sameModel(a: Selection, b: Selection) {
  return a.model === b.model && a.effort === b.effort && a.provider === b.provider && a.baseUrl === b.baseUrl
}
export function variants(provider: Provider, base: Selection) {
  return [...new Set([base.model, ...provider.models.map((m) => m.id)])]
}
export function switchPreset(p: Provider, base: Selection, model: string): Selection {
  const allowed = allowedEfforts(p, model)
  return {
    ...base,
    model,
    effort: model === base.model ? base.effort : allowed.includes('default') ? 'default' : allowed[0],
  }
}
const short: Record<string, string> = { default: '默认', disabled: '关闭思考', none: '关闭推理' }
const roomChoices = new Map<string, ModelRoute>()
window.addEventListener('quoteflow:session-ended', () => roomChoices.clear())

export function useModelPicker(
  s: State,
  reload: () => Promise<void>,
  initial?: ModelRoute,
  { busy = false, room }: { busy?: boolean; room?: string } = {}
) {
  const key = room ? s.user.id + '|' + room : ''
  const [choice, save] = useState<{ key: string; value?: ModelRoute }>(() => ({
    key,
    value: key ? roomChoices.get(key) : initial,
  }))
  const [settings, configure] = useState(false)
  const base = s.selection
  const p = s.modelOptions
  const picked = key === choice.key ? choice.value : roomChoices.get(key)
  const automatic = base && p ? { mode: 'direct' as const, base, target: base } : undefined
  // Never reinterpret an old selection as consent for a different endpoint.
  const route: ModelRoute | undefined =
    picked?.mode === 'local'
      ? picked
      : picked?.base && (!base || !sameModel(base, picked.base))
        ? { mode: 'local' }
        : picked || automatic || (!s.model ? { mode: 'local' } : undefined)
  const local = route?.mode === 'local'
  const target = route?.target
  const mode = local
    ? 'local'
    : route?.mode === 'auto'
      ? 'auto'
      : target
        ? 'id:' + target.model
        : 'environment'
  const list = p && target ? allowedEfforts(p, target.model) : []
  function choose(value?: ModelRoute) {
    save({ key, value })
    if (key) {
      if (value) roomChoices.set(key, value)
      else roomChoices.delete(key)
    }
  }
  function change(model: string) {
    if (model === 'settings') {
      configure(true)
      return
    }
    if (model === 'local') {
      choose({ mode: 'local' })
      return
    }
    if (!base || !p) {
      choose()
      return
    }
    if (model === 'auto') {
      choose({ mode: 'auto', base, target: base })
      return
    }
    choose({ mode: 'direct', base, target: switchPreset(p, base, model.slice(3)) })
  }
  const label = local ? '本地规则' : mode === 'auto' ? '自动 · ' + target?.model : target?.model || s.model
  const hint = local
    ? '本地处理，不调用外部模型'
    : mode === 'auto'
      ? '简单单品先在本地核价，其他询价可能调用所选模型'
      : '本次对话使用此模型，调用可能计费。设置中的默认模型保持不变。'
  const selector = (
    <div className="qf-model-picker" role="group" aria-label="本次对话的模型设置">
      <div className="qf-select" title={hint}>
        <Cpu size={14} />
        <span>{label}</span>
        <ChevronDown size={12} />
        <select disabled={busy} aria-label="对话模型" value={mode} onChange={(e) => change(e.target.value)}>
          <option value="local">本地规则 · 不调用模型</option>
          {!base && s.model && <option value="environment">{s.model} · 服务默认</option>}
          {base && p && (
            <>
              {!room && <option value="auto">自动 · 简单询价在本地完成</option>}
              <optgroup label={p.name + ' · 本次对话'}>
                {variants(p, base).map((id) => (
                  <option key={id} value={'id:' + id}>
                    {id}
                    {id === base.model ? ' · 默认' : ''}
                  </option>
                ))}
              </optgroup>
            </>
          )}
          <option value="settings">{base ? '更换服务商或自定义模型…' : '连接模型…'}</option>
        </select>
      </div>
      {target && p && (
        <div className="qf-select qf-effort" title={'推理强度 · ' + efforts[target.effort]}>
          <Gauge size={14} />
          <span>{short[target.effort] || efforts[target.effort]}</span>
          <ChevronDown size={12} />
          <select
            aria-label="对话推理强度"
            disabled={busy || list.length < 2}
            value={target.effort}
            onChange={(e) => choose({ ...route!, target: { ...target, effort: e.target.value } })}
          >
            {list.map((level) => (
              <option value={level} key={level}>
                {efforts[level]}
              </option>
            ))}
          </select>
        </div>
      )}
      {settings &&
        createPortal(
          <Modal title="设置默认连接" close={() => configure(false)}>
            <div className="model-connect-pop">
              <p>连接成功后会更新本次登录的默认服务。切换模型或推理强度可直接用输入框下方的选项。</p>
              <ModelSettings
                reload={async () => {
                  await reload()
                  choose()
                }}
              />
            </div>
          </Modal>,
          document.body
        )}
    </div>
  )
  return { route, selector }
}
