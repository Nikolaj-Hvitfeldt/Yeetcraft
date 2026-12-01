import { useState } from 'react'
import type { ReviewItem, ReviewQueue } from '../../api/types'
import { CharacterGuid } from './CharacterGuid'
import {
  describeCause,
  describeEncounter,
  formatDateTime,
  REASON_HELP,
  REASON_LABELS,
} from '../../utils/review-format'

const BUTTON_CLASS =
  'min-h-9 rounded-[20px] border border-accent-primary px-lg text-xs font-semibold text-accent-primary transition-colors hover:bg-overlay-dark disabled:cursor-not-allowed disabled:opacity-40'

const SELECT_CLASS =
  'min-h-9 w-full rounded-md border border-border-subtle bg-surface-section px-md text-xs text-text-primary outline-none focus:border-accent-primary sm:w-auto sm:min-w-[220px]'

/** One held (quarantined) upload with the fix that applies to its reason. */
export function ReviewItemCard({
  item,
  assignableCharacters,
  assignableDungeons,
  disabled,
  onAssignCharacter,
  onAssignDungeon,
  onRecheck,
}: ReviewItemCardProps) {
  const [characterId, setCharacterId] = useState('')
  const [dungeonId, setDungeonId] = useState('')
  const isOpen = item.status === 'open'
  const selectedCharacter = assignableCharacters.find((character) => character.id === characterId)
  const selectedDungeon = assignableDungeons.find((dungeon) => dungeon.id === dungeonId)

  return (
    <article
      aria-label={`${REASON_LABELS[item.reasonCode]}, ${formatDateTime(item.deathInstant)}`}
      className="flex flex-col gap-md rounded-md border border-border-subtle bg-surface-base p-lg"
    >
      <div className="flex flex-wrap items-center justify-between gap-sm">
        <span
          className={
            isOpen
              ? 'rounded-pill border border-amber-400/50 px-md py-xs text-xs font-semibold text-amber-300'
              : 'rounded-pill border border-border-subtle px-md py-xs text-xs font-semibold text-text-secondary'
          }
        >
          {isOpen
            ? REASON_LABELS[item.reasonCode]
            : `Accepted · was ${REASON_LABELS[item.reasonCode].toLowerCase()}`}
        </span>
        <span className="text-xs text-text-tertiary">
          Last uploaded {formatDateTime(item.lastSeenAt)}
        </span>
      </div>

      <dl className="grid grid-cols-1 gap-x-xl gap-y-xs text-xs sm:grid-cols-[max-content_1fr]">
        <dt className="text-text-tertiary">In-game character</dt>
        <dd className="text-text-primary">
          <CharacterGuid guid={item.characterGuid} />
          {item.character ? (
            <span className="ml-sm font-sans text-text-secondary">
              ({item.character.playerDisplayName} · {item.character.name})
            </span>
          ) : null}
        </dd>
        <dt className="text-text-tertiary">Dungeon</dt>
        <dd className="text-text-primary">
          {item.dungeon ? item.dungeon.name : `Unknown challenge map ${item.run.challengeMapId}`} +
          {item.run.keystoneLevel} · {describeEncounter(item.encounterId)}
        </dd>
        <dt className="text-text-tertiary">Died</dt>
        <dd className="text-text-primary">
          {formatDateTime(item.deathInstant)} (run started {formatDateTime(item.run.startedAt)})
        </dd>
        {item.seasonHint ? (
          <>
            <dt className="text-text-tertiary">Companion season</dt>
            <dd className="text-text-primary">{item.seasonHint.name || 'Unknown season'}</dd>
          </>
        ) : null}
        <dt className="text-text-tertiary">Cause</dt>
        <dd className="text-text-primary">{describeCause(item.primaryCause)}</dd>
      </dl>

      {isOpen ? (
        <>
          <p className="text-xs text-text-secondary">{REASON_HELP[item.reasonCode]}</p>

          {item.reasonCode === 'unknown_character' ? (
            assignableCharacters.length === 0 ? (
              <p className="text-xs text-text-secondary">
                Every character already has an in-game link. Add the character on the server first,
                then come back.
              </p>
            ) : (
              <div className="flex flex-col gap-sm sm:flex-row sm:items-center">
                <label className="sr-only" htmlFor={`character-${item.id}`}>
                  Character to link
                </label>
                <select
                  id={`character-${item.id}`}
                  value={characterId}
                  onChange={(event) => setCharacterId(event.target.value)}
                  disabled={disabled}
                  className={SELECT_CLASS}
                >
                  <option value="">Choose a character…</option>
                  {assignableCharacters.map((character) => (
                    <option key={character.id} value={character.id}>
                      {character.playerDisplayName} · {character.name}
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={disabled || !selectedCharacter}
                  onClick={() => onAssignCharacter(item, characterId)}
                  className={BUTTON_CLASS}
                >
                  {selectedCharacter
                    ? `Link to ${selectedCharacter.playerDisplayName} · ${selectedCharacter.name}`
                    : 'Link character'}
                </button>
              </div>
            )
          ) : null}

          {item.reasonCode === 'unmapped_challenge_map' ? (
            assignableDungeons.length === 0 ? (
              <p className="text-xs text-text-secondary">
                Every dungeon already has a challenge map. Add the dungeon on the server first, then
                come back.
              </p>
            ) : (
              <div className="flex flex-col gap-sm sm:flex-row sm:items-center">
                <label className="sr-only" htmlFor={`dungeon-${item.id}`}>
                  Dungeon to link
                </label>
                <select
                  id={`dungeon-${item.id}`}
                  value={dungeonId}
                  onChange={(event) => setDungeonId(event.target.value)}
                  disabled={disabled}
                  className={SELECT_CLASS}
                >
                  <option value="">Choose a dungeon…</option>
                  {assignableDungeons.map((dungeon) => (
                    <option key={dungeon.id} value={dungeon.id}>
                      {dungeon.name}
                    </option>
                  ))}
                </select>
                <button
                  type="button"
                  disabled={disabled || !selectedDungeon}
                  onClick={() => onAssignDungeon(item, dungeonId)}
                  className={BUTTON_CLASS}
                >
                  {selectedDungeon
                    ? `Link map ${item.run.challengeMapId} to ${selectedDungeon.name}`
                    : 'Link dungeon'}
                </button>
              </div>
            )
          ) : null}

          <div>
            <button
              type="button"
              disabled={disabled}
              onClick={() => onRecheck(item)}
              className="text-xs font-semibold text-accent-primary underline-offset-2 hover:underline disabled:opacity-40 disabled:no-underline"
            >
              Re-check this upload
            </button>
          </div>
        </>
      ) : null}
    </article>
  )
}

interface ReviewItemCardProps {
  item: ReviewItem
  assignableCharacters: ReviewQueue['assignableCharacters']
  assignableDungeons: ReviewQueue['assignableDungeons']
  disabled: boolean
  onAssignCharacter: (item: ReviewItem, characterId: string) => void
  onAssignDungeon: (item: ReviewItem, dungeonId: string) => void
  onRecheck: (item: ReviewItem) => void
}
