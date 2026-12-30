import { Check, Link2, TriangleAlert } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { createChannelRoutingPercentFormatter } from '@/features/channels/lib/channel-routing'
import { cn } from '@/lib/utils'

export interface ModelAudit {
  requested?: string
  sent: string
  returned?: string
  codex?: {
    channel_id: number
    binding: 'new' | 'reused' | 'switched' | 'inactive'
    prefix_injected?: boolean
    cache_key_scoped?: boolean
  }
  route?: {
    channel_id: number
    name?: string
    group: string
    kind: 'weighted' | 'reused' | 'switched' | 'specified' | 'retry'
    truncated?: boolean
    candidates?: {
      channel_id: number
      name?: string
      priority: number
      weight: number
      share: number
      reason: string
    }[]
  }
  model_consistency?: 'match' | 'mismatch' | 'variant' | 'conflict' | 'missing'
}

function useConsistencyLabels() {
  const { t } = useTranslation()
  return {
    all: t('All'),
    match: t('Consistent'),
    mismatch: t('Inconsistent'),
    variant: t('Version difference'),
    conflict: t('Stream conflict'),
    missing: t('Not provided by upstream'),
    unrecorded: t('Not recorded'),
  }
}

export function ModelConsistencyFilter(props: {
  id?: string
  value?: string
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const labels = useConsistencyLabels()
  const items = Object.entries(labels).map(([value, label]) => ({ value, label }))
  const selected = items.find((item) => item.value === props.value) ?? items[0]
  return (
    <Select
      items={items}
      value={selected.value}
      onValueChange={(value) => props.onChange(value === 'all' ? '' : value ?? '')}
    >
      <SelectTrigger id={props.id} aria-label={t('Model consistency')} className='w-full min-w-0'>
        <SelectValue>
          {!props.id && selected.value === 'all' ? t('Model consistency') : selected.label}
        </SelectValue>
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false}>
        <SelectGroup>
          {items.map(({ value, label }) => (
            <SelectItem key={value} value={value}>{label}</SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}

export function ModelAuditBadge({ audit }: { audit?: ModelAudit }) {
  const labels = useConsistencyLabels()
  const status = audit?.model_consistency ?? 'unrecorded'
  const warning = status === 'mismatch' || status === 'conflict'
  return (
    <span
      className={cn(
        'inline-flex max-w-full items-center gap-1 text-xs font-medium whitespace-normal wrap-anywhere',
        'text-muted-foreground',
        warning && 'text-orange-700 dark:text-orange-300',
        status === 'match' && 'text-emerald-700 dark:text-emerald-300',
        status === 'variant' && 'text-amber-700 dark:text-amber-300'
      )}
    >
      {warning && <TriangleAlert aria-hidden='true' className='size-3.5 shrink-0' />}
      {labels[status] ?? labels.unrecorded}
    </span>
  )
}

function ChannelAffinityDetails({ codex }: { codex?: ModelAudit['codex'] }) {
  const { t } = useTranslation()
  const unknown = t('Not recorded')
  const binding = codex?.binding
  const switched = binding === 'switched'
  const retained = binding === 'new' || binding === 'reused'
  const scoped = codex?.cache_key_scoped
  const injected = codex?.prefix_injected
  let session = unknown
  if (binding === 'new') session = t('First binding')
  if (binding === 'reused') session = t('Reused binding')
  if (switched) session = t('Rebound')
  if (binding === 'inactive') session = t('Not applied')

  let change = unknown
  if (retained) change = t('Not switched')
  if (switched) change = t('Switched')

  let cache = unknown
  if (injected === true) cache = t('Injected')
  if (injected === false) cache = t('Not injected')
  if (scoped === true) cache = t('Scoped to account and session')
  if (scoped === false) cache = t('Not applied')

  const rows = [
    {
      label: t('Actual channel'),
      value: codex && Number.isSafeInteger(codex.channel_id) && codex.channel_id > 0
        ? `#${codex.channel_id} · Codex`
        : unknown,
    },
    {
      label: t('Session binding'),
      value: session,
      confirmed: retained,
      warning: switched,
    },
    {
      label: t('Account switch'),
      value: change,
      warning: switched,
    },
    {
      label: typeof scoped === 'boolean' ? t('Cache key') : t('Cache prefix'),
      value: cache,
      confirmed: scoped ?? injected,
    },
  ]

  return (
    <section className='min-w-0 space-y-2 border-t pt-3'>
      <h4 className='flex items-center gap-2 font-semibold'>
        {t('Channel Affinity')}
        <Link2 aria-hidden='true' className='text-muted-foreground size-4 shrink-0' />
      </h4>
      <dl className='space-y-2'>
        {rows.map(({ label, value, confirmed, warning }) => (
          <div key={label} className='grid min-w-0 grid-cols-[40%_minmax(0,1fr)] gap-2'>
            <dt className='text-muted-foreground wrap-anywhere'>{label}</dt>
            <dd
              className={cn(
                'min-w-0 font-medium whitespace-normal wrap-anywhere',
                value === unknown && 'text-muted-foreground',
                confirmed && 'text-emerald-700 dark:text-emerald-300',
                warning && 'text-orange-700 dark:text-orange-300'
              )}
            >
              {confirmed && <Check aria-hidden='true' className='me-1 inline size-4' />}
              {value}
            </dd>
          </div>
        ))}
      </dl>
      {scoped === true && (
        <p className='text-muted-foreground text-xs'>
          {t('The cache key does not change the prompt. Check the returned usage for cache hits.')}
        </p>
      )}
      {scoped === undefined && injected === true && (
        <p className='text-muted-foreground text-xs'>
          {t('The prefix was added to the upstream request. Check the returned usage for cache hits.')}
        </p>
      )}
    </section>
  )
}

function ChannelDecisionDetails({ route }: { route?: ModelAudit['route'] }) {
  const { t, i18n } = useTranslation()
  if (!route || !Number.isSafeInteger(route.channel_id) || route.channel_id <= 0) {
    return <p className='text-muted-foreground border-t pt-3'>{t('Selection reason not recorded')}</p>
  }
  const kinds = {
    weighted: t('First weighted assignment'),
    reused: t('Reused binding'),
    switched: t('Switched before dispatch'),
    specified: t('Specified channel'),
    retry: t('Retry'),
  }
  const reasons: Record<string, string> = {
    selected: t('Selected'),
    not_drawn: t('Not drawn'),
    other_tier: t('Different priority tier'),
    lower_priority: t('Lower priority'),
    zero_weight: t('Zero effective weight'),
    account_cooling_down: t('Account cooling down'),
    account_not_eligible: t('No eligible account'),
    state_unavailable: t('Account status unavailable'),
    retry_target_mismatch: t('Retry target mismatch'),
    request_failed_credentials: t('Excluded from this retry'),
    excluded: t('Excluded'),
  }
  const percent = createChannelRoutingPercentFormatter(i18n.resolvedLanguage || i18n.language)
  const candidates = Array.isArray(route.candidates) ? route.candidates : []
  return (
    <section className='min-w-0 space-y-3 border-t pt-3 wrap-anywhere'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h4 className='font-semibold'>{t('Why channel #{{id}}?', { id: route.channel_id })}</h4>
        <span className='bg-primary/10 text-primary rounded-md px-2 py-1 font-medium'>
          {Object.hasOwn(kinds, route.kind) ? kinds[route.kind] : t('Not recorded')}
        </span>
      </div>
      <p>{t('Group')} · {route.group || t('Not recorded')} · #{route.channel_id} {route.name}</p>
      {candidates.length > 0 && (
        <ul className='space-y-2' aria-label={t('Candidates at dispatch')}>
          {candidates.map((candidate) => (
            <li
              key={candidate.channel_id}
              className={cn('min-w-0 space-y-2 rounded-lg border p-3', candidate.reason === 'selected' && 'border-primary/30 bg-primary/5')}
            >
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <strong>#{candidate.channel_id} {candidate.name}</strong>
                <span>{Object.hasOwn(reasons, candidate.reason) ? reasons[candidate.reason] : t('Not recorded')}</span>
              </div>
              <div className='text-muted-foreground flex flex-wrap justify-between gap-2 text-xs tabular-nums'>
                <span>{t('Priority')} {candidate.priority}</span>
                <span>{t('Weight')} {candidate.weight}</span>
                {candidate.share > 0 && (
                  <span>{t('Expected share')} {percent.format(candidate.share)}</span>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
      {route.truncated && <p role='status'>{t('Candidate list truncated')}</p>}
    </section>
  )
}

export function ModelAuditDetails(props: { audit?: ModelAudit; requested?: string }) {
  const { t } = useTranslation()
  const { audit } = props
  const rows = [
    [t('Request Model'), audit?.requested || props.requested],
    [t('Model sent upstream'), audit?.sent],
    [t('Upstream response model'), audit?.returned],
  ]
  return (
    <section className='bg-muted/30 min-w-0 space-y-3 rounded-lg border p-3 text-sm'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <h4 className='font-semibold'>{t('Model routing')}</h4>
        <ModelAuditBadge audit={audit} />
      </div>
      <dl className='space-y-2'>
        {rows.map(([label, model]) => (
          <div key={label} className='grid min-w-0 grid-cols-[40%_minmax(0,1fr)] gap-2'>
            <dt className='text-muted-foreground wrap-anywhere'>{label}</dt>
            <dd className='font-mono whitespace-normal wrap-anywhere'>{model || '—'}</dd>
          </div>
        ))}
      </dl>
      <ChannelDecisionDetails route={audit?.route} />
      <ChannelAffinityDetails codex={audit?.codex} />
      <div className='text-muted-foreground space-y-1 border-t pt-2 text-xs'>
        {audit?.model_consistency === 'conflict' && (
          <p className='text-orange-700 dark:text-orange-300'>
            {t('Stream events disagree. The final model takes precedence when available.')}
          </p>
        )}
        <p>{t('Only sent and returned names are compared. This check does not affect billing.')}</p>
        <p>{t('The upstream reports the model name. Its internal execution cannot be verified.')}</p>
      </div>
    </section>
  )
}
