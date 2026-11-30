/* Copyright (C) 2026 ForceMind. AGPL-3.0-or-later. */
import { useContext } from 'react'
import { useTranslation } from 'react-i18next'

import { SummaryDisclosure } from '@/components/summary-disclosure'
import { formatQuotaDuration } from '@/features/channels/lib/quota-history'
import type { ChannelQuotaChangeItem } from '@/features/channels/types'
import { nativeWindowResetAt, nativeWindowResetLabel, nativeWindowState, nativeWindowUsage } from '@/features/personal-upstream/window-state'
import { formatTimestampToDate } from '@/lib/format'
import { cn } from '@/lib/utils'

import { formatWindowCountdown, windowName } from './connection-format'
import { ConnectionEvidenceContext } from './connection-evidence-context'
import { describeConnectionWindow, isHistoricalConnectionWindow, savedBalanceAmount } from './window-state'

const fiveHourWindowDuration = 5 * 3600
const subscriptionWindowDurations = [fiveHourWindowDuration, 7 * 24 * 3600]

type EvidenceRow =
  | { item: ChannelQuotaChangeItem; duration: number | undefined }
  | { item: null; duration: number }

function subscriptionWindowDuration(item: ChannelQuotaChangeItem): number | undefined {
  if (item.metric_type !== 'codex_rate_limit' || item.source === 'codex_relay_usage_limit') return
  if (item.window_seconds && item.window_seconds > 0) return item.window_seconds
  if (item.window_type === 'five_hour' || item.window_type === '5h') return fiveHourWindowDuration
  if (item.window_type === 'weekly') return subscriptionWindowDurations[1]
}

/** Counts describe this saved series and do not claim old failures recovered. */
export function ConnectionEvidenceQuality(props: { item: ChannelQuotaChangeItem }) {
  const { t } = useTranslation()
  const errors = props.item.data_quality?.error_count
  const unsupported = props.item.data_quality?.unsupported_count
  const hasErrors = Number.isSafeInteger(errors) && (errors ?? 0) > 0
  const hasUnsupported = Number.isSafeInteger(unsupported) && (unsupported ?? 0) > 0
  if (!hasErrors && !hasUnsupported) return null
  return <div className='text-caption text-muted-foreground min-w-0 wrap-anywhere'>
    {hasErrors && <p>{t('Failed samples in this series: {{count}}', { count: errors })}</p>}
    {hasUnsupported && <p>{t('Unsupported samples in this series: {{count}}', { count: unsupported })}</p>}
  </div>
}

/** Every saved series keeps its own state and observation time. */
export function ConnectionEvidenceSummary(props: {
  windows: ChannelQuotaChangeItem[]
  /** False when the saved windows could not be read. */
  windowsKnown: boolean
  windowsIncomplete?: boolean
  windowsLoading: boolean
  now: number
  compact?: boolean
  showResetTime?: boolean
  showSubscriptionCountdown?: boolean
}) {
  const { t } = useTranslation()
  if (props.windowsLoading) {
    return <span>{t('Loading...')}</span>
  }
  if (!props.windowsKnown && !props.windowsIncomplete) {
    return <span>{t('Account windows could not be read')}</span>
  }
  const noSavedWindows = props.windows.length === 0 && !props.windowsIncomplete
  if (noSavedWindows && !props.showSubscriptionCountdown) {
    return <div><p>{t('No saved window sample')}</p><p>{t('Window query capability unknown')}</p></div>
  }
  const hasBalance = props.windows.some((item) => item.metric_type === 'balance')
  const rows = props.windows
    .filter((item) => !(
      props.showSubscriptionCountdown &&
      item.source === 'codex_wham_usage' &&
      isHistoricalConnectionWindow(item, props.windows, props.now)
    ))
    .map((item) => ({ item, duration: subscriptionWindowDuration(item) }))
  const visibleRows = props.showSubscriptionCountdown
    ? [
        ...subscriptionWindowDurations.flatMap<EvidenceRow>((duration) => {
          const matches = rows.filter((row) => row.duration === duration)
          if (matches.length > 0 || duration === fiveHourWindowDuration) return matches
          return [{ item: null, duration }]
        }),
        ...rows.filter((row) => row.duration === undefined || !subscriptionWindowDurations.includes(row.duration)),
      ]
    : rows
  let label = props.compact ? t('Current account windows') : t('Saved account windows')
  if (hasBalance) label = t('Saved quota evidence')
  return (
    <div className='flex min-w-0 flex-col gap-1'>
    {props.windowsIncomplete && <p role='status' className='text-warning'>{t('Saved quota evidence is incomplete. Missing series and earlier failures may be omitted.')}</p>}
    {noSavedWindows && <div><p>{t('No saved window sample')}</p><p>{t('Window query capability unknown')}</p></div>}
    <ul aria-label={label} className={cn('flex min-w-0', props.compact && !props.showSubscriptionCountdown ? 'flex-wrap gap-x-3 gap-y-1' : 'flex-col gap-2')}>
      {visibleRows.map(({ item, duration }) => {
        if (!item) {
          return <li key={duration} className='min-w-0 wrap-anywhere'>
            {formatQuotaDuration(duration, t)} · {t('Remaining quota')}: {t('Unknown')} · {t('Reset time unknown')}
          </li>
        }
        const used = nativeWindowUsage(item)
        const resetAt = props.showSubscriptionCountdown ? nativeWindowResetAt(item) : null
        let reset = props.showResetTime
          ? nativeWindowResetLabel(item, props.now, t)
          : null
        if (resetAt !== null && resetAt > props.now && nativeWindowState(item, props.now) === 'available') {
          reset = t('Resets in {{duration}}', { duration: formatWindowCountdown(resetAt - props.now, t) })
        }
        const balance = savedBalanceAmount(item)
        const state = describeConnectionWindow(item, props.windows, props.now, t)
        let stateLabel = state.label
        if (props.compact && isHistoricalConnectionWindow(item, props.windows, props.now)) {
          if (!props.showSubscriptionCountdown) {
            stateLabel = t('Saved sample error; recovery unconfirmed')
          } else {
            // A separate series can still be failing while another has a newer snapshot.
            stateLabel = item.source?.startsWith('codex_wham_usage_')
              ? t('WHAM usage sample failed')
              : t('Usage sample failed')
          }
        }
        const name = props.showSubscriptionCountdown && duration !== undefined && subscriptionWindowDurations.includes(duration)
          ? formatQuotaDuration(duration, t)
          : windowName(item, t)
        let summary = used === null
          ? t('{{window}}: {{state}}', { window: name, state: stateLabel })
          : t('{{window}} · {{value}}% left', { window: name, value: Math.round(100 - used) })
        if (balance !== null) {
          summary = t('{{window}}: {{value}} {{unit}}', {
            window: windowName(item, t),
            value: balance,
            unit: item.currency || item.unit || t('Unknown'),
          })
        }
        const observed = item.observed_at
        const time =
          Number.isSafeInteger(observed) && (observed ?? 0) > 0
            ? t('Observed {{time}}', {
                time: formatTimestampToDate(observed as number),
              })
            : t('No timestamp')
        return (
          <li
            key={item.series_id ?? `${item.channel_id}:${item.source}:${item.account_label ?? ''}:${item.window_type}:${item.window_seconds ?? ''}:${item.observed_at ?? ''}`}
            className={cn('min-w-0 wrap-anywhere', props.compact && state.variant === 'danger' && 'text-destructive', props.compact && state.variant === 'warning' && 'text-warning')}
          >
            <span>
              {[summary, props.showSubscriptionCountdown && duration !== undefined && used === null ? `${t('Remaining quota')}: ${t('Unknown')}` : null, used !== null || balance !== null ? stateLabel : null, props.compact ? null : time]
                .filter(Boolean)
                .join(' · ')}
            </span>
            {reset && (
              <>
                {' · '}
                <span className='text-muted-foreground'>{reset}</span>
              </>
            )}
            {!props.compact && (
              <dl className='mt-1 flex min-w-0 flex-col gap-1'>
                <div>
                  <dt className='sr-only'>{t('Account')}</dt>
                  <dd>{item.account_label || t('Account identity unknown')}</dd>
                </div>
                <div className='flex min-w-0 flex-wrap gap-x-1'>
                  <dt>{t('Source')}:</dt>
                  <dd className='min-w-0 font-mono wrap-anywhere'>{item.source || t('Unknown')}</dd>
                </div>
              </dl>
            )}
            {(item.status === 'error' || item.status === 'unsupported') && !props.compact && (
              <p className='mt-1'>{state.description}</p>
            )}
            {!props.compact && <ConnectionEvidenceQuality item={item} />}
          </li>
        )
      })}
    </ul>
    {props.compact && hasBalance && !props.windows.some((item) => item.metric_type === 'codex_rate_limit') && (
      <p>{t('Window query capability unknown')}</p>
    )}
    </div>
  )
}


export function ChannelSavedEvidence(props: { channelId: number; subscription: boolean }) {
  const { t } = useTranslation()
  const evidence = useContext(ConnectionEvidenceContext)
  if (!evidence) return null
  const windows = evidence.data?.filter((item) => item.channel_id === props.channelId) ?? []
  return <div className='flex min-w-0 flex-col gap-1'>
    <ConnectionEvidenceSummary windows={windows} windowsKnown={evidence.known} windowsIncomplete={evidence.incomplete} windowsLoading={evidence.loading} now={evidence.now} compact showResetTime showSubscriptionCountdown={props.subscription || windows.some((item) => item.metric_type === 'codex_rate_limit')} />
    {(evidence.known || evidence.incomplete) && windows.length > 0 && <SummaryDisclosure key={`${evidence.identity}:${props.channelId}:evidence`} summary={t('Saved evidence details ({{count}})', { count: windows.length })}>
      <ConnectionEvidenceSummary windows={windows} windowsKnown={evidence.known} windowsIncomplete={evidence.incomplete} windowsLoading={evidence.loading} now={evidence.now} showResetTime />
    </SummaryDisclosure>}
  </div>
}
