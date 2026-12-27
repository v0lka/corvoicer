import { useState } from 'react'
import data, { type EmojiMartData } from '@emoji-mart/data'
import ru from '@emoji-mart/data/i18n/ru.json'
import en from '@emoji-mart/data/i18n/en.json'

import { usePreferences, useText } from '../stores/preferences'

const { categories, emojis } = data as EmojiMartData
const pageSize = 36

export function EmojiPalette({ insert }: { insert: (native: string) => void }) {
  const t = useText()
  const labels: Record<string, string> = usePreferences((s) => s.language) === 'ru' ? ru.categories : en.categories
  const [group, setGroup] = useState(0)
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(0)
  const needle = query.trim().toLowerCase()
  const items = needle
    ? Object.values(emojis).filter((e) =>
        [e.id, e.name, ...e.keywords].some((word) => word.toLowerCase().includes(needle))
      )
    : categories[group].emojis.map((id) => emojis[id])
  return (
    <>
      <div className="flex flex-wrap gap-2">
        {['👍', '❤️', '😂', '🎉', '😮', '👋', '🙏', '🔥'].map((native) => (
          <button className="btn text-xl" key={native} onClick={() => insert(native)}>
            {native}
          </button>
        ))}
      </div>
      <label className="block">
        {t('Search by English name', 'Поиск по английскому названию')}
        <input
          type="search"
          className="field"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setPage(0)
          }}
        />
      </label>
      <select
        aria-label={t('Category', 'Категория')}
        className="field"
        value={group}
        disabled={!!needle}
        onChange={(e) => {
          setGroup(+e.target.value)
          setPage(0)
        }}
      >
        {categories.map(({ id }, i) => (
          <option key={id} value={i}>
            {labels[id]}
          </option>
        ))}
      </select>
      <div className="flex flex-wrap items-center justify-between">
        <button className="btn" disabled={!page} onClick={() => setPage(page - 1)}>
          {t('Previous', 'Назад')}
        </button>
        <span role="status">
          {items.length ? page + 1 + ' / ' + Math.ceil(items.length / pageSize) : t('No results', 'Нет совпадений')}
        </span>
        <button className="btn" disabled={(page + 1) * pageSize >= items.length} onClick={() => setPage(page + 1)}>
          {t('Next', 'Далее')}
        </button>
      </div>
      <div className="grid grid-cols-6 gap-1">
        {items.slice(page * pageSize, (page + 1) * pageSize).map((e) => (
          <button
            key={e.id}
            className="text-xl rounded-lg hover:bg-mocha-surface0 py-1"
            title={e.name}
            onClick={() => insert(e.skins[0].native)}
          >
            {e.skins[0].native}
          </button>
        ))}
      </div>
    </>
  )
}
