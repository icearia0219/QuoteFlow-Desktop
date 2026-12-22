import { TriangleAlert } from 'lucide-react'
import { money } from './shared'
import type { OptionComparison, Quote, Item } from './types'
import './quote-options.css'

function Amount({ item }: { item: Item }) {
  return (
    <div className="qfo-amount">
      <span>
        {item.qty} {item.unit} × {money(item.price, true)}
      </span>
      <span>{money(item.qty * item.price, true)}</span>
    </div>
  )
}

// Each server option is a complete independent quote. Only the final line
// differs between the options, so the shared lines need displaying just once.
export function QuoteOptions({
  comparison,
  onChoose,
  disabled = false,
}: {
  comparison: OptionComparison
  onChoose?: (option: Quote) => void
  disabled?: boolean
}) {
  const { options, question } = comparison
  if (question || options.length < 2)
    return (
      <p className="qfo-notice" role="status">
        {question || '请先确认需要比较的商品和数量。'}
      </p>
    )
  const shared = options[0].items.slice(0, -1)
  return (
    <div className="qfo" role="group" aria-label="备选方案">
      <p className="qfo-hint">
        {onChoose ? '两种数量分别试算，选中后仅带入一份草稿。' : '两种数量分别试算，不合并计价。'}
      </p>
      {!!shared.length && (
        <section className="qfo-group">
          <h3>两组都含</h3>
          {shared.map((item) => (
            <div key={item.productId} className="qfo-common">
              <span>{item.name}</span>
              <Amount item={item} />
            </div>
          ))}
        </section>
      )}
      {options.map((option, i) => {
        const item = option.items[option.items.length - 1]
        const label = '方案 ' + String.fromCharCode(65 + i)
        const issues = [...(option.questions || []), ...(option.warnings || [])]
        return (
          <section key={label} className="qfo-group">
            <h3>
              {label} · {item.name}
            </h3>
            <Amount item={item} />
            <div className="qfo-total">
              <span>{issues.length ? '待核对金额' : '合计'}</span>
              <strong>{money(option.total, true)}</strong>
            </div>
            {issues.map((issue) => (
              <p className="qfo-notice" key={issue}>
                <TriangleAlert size={15} />
                {issue}
              </p>
            ))}
            {onChoose && (
              <button
                type="button"
                className="qfo-select"
                disabled={disabled || !!issues.length}
                onClick={() => onChoose(option)}
              >
                按{label} 建草稿
              </button>
            )}
          </section>
        )
      })}
    </div>
  )
}
