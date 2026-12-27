import { useState } from 'react'

import type { Change } from '../hooks/useCinema'
import { useText } from '../stores/preferences'
import type { CinemaPoll } from '../types'

interface Props {
  poll: CinemaPoll | null
  host: boolean
  send: (change: Change) => Promise<boolean>
}
export function FilmPoll({ poll, host, send }: Props) {
  const t = useText()
  const [question, setQuestion] = useState(t('What shall we watch next?', 'Что смотрим дальше?'))
  const [text, setText] = useState('')
  const options = text
    .split('\n')
    .map((o) => o.trim())
    .filter(Boolean)
  const valid =
    question.trim() &&
    options.length >= 2 &&
    options.length <= 6 &&
    options.every((o) => o.length <= 80) &&
    new Set(options.map((o) => o.toLowerCase())).size === options.length
  const totals = poll?.totals
  const tied = totals && !poll.winner
  return (
    <>
      {poll && (
        <div className="space-y-3 break-words">
          <h3 className="text-lg font-semibold">{poll.question}</h3>
          <p className="hint">
            {!totals
              ? t(
                  'You can change your vote. Results appear after closing.',
                  'Голос можно изменить. Итоги появятся после закрытия.'
                )
              : tied
                ? t('Tie · The owner chooses among the leaders.', 'Ничья · Владелец выбирает из лидеров.')
                : t('Winner', 'Выбран фильм') + ' · ' + poll.options[poll.winner - 1]}
          </p>
          {poll.options.map((o, i) => (
            <div key={o}>
              {!totals ? (
                <button
                  className="choice w-full text-left"
                  aria-pressed={poll.choice === i + 1}
                  onClick={() => void send({ action: 'vote', choice: i + 1 })}
                >
                  {o}
                  {poll.choice === i + 1 ? ' ✓' : ''}
                </button>
              ) : (
                <div className="flex items-center justify-between gap-2">
                  <span className="min-w-0">
                    {o} · {totals[i]}
                  </span>
                  {host && tied && totals[i] === Math.max(...totals) && (
                    <button className="btn" onClick={() => void send({ action: 'decide', choice: i + 1 })}>
                      {t('Choose', 'Выбрать')} {o}
                    </button>
                  )}
                </div>
              )}
            </div>
          ))}
          {host && !totals && (
            <button className="primary" onClick={() => void send({ action: 'close_poll' })}>
              {t('Close poll', 'Закрыть опрос')}
            </button>
          )}
        </div>
      )}
      {!poll && !host && <p>{t('No poll yet', 'Опроса пока нет')}</p>}
      {host && (!poll || !!poll.winner) && (
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault()
            if (valid && (await send({ action: 'poll', value: question, options }))) setText('')
          }}
        >
          <label className="block">
            {t('Question', 'Вопрос')}
            <input
              className="field"
              maxLength={120}
              value={question}
              onChange={(e) => setQuestion(e.target.value)}
            />
          </label>
          <label className="block">
            {t(
              '2–6 different titles, one per line (up to 80 characters)',
              '2–6 разных фильмов, по одному в строке (до 80 символов)'
            )}
            <textarea
              className="field"
              rows={4}
              maxLength={486}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          </label>
          <button className="primary" disabled={!valid}>
            {t('Open poll', 'Начать опрос')}
          </button>
        </form>
      )}
    </>
  )
}
