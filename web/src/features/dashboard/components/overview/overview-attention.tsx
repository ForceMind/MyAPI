/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or any later
version.
*/
import { Alert02Icon, Cancel01Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { Link } from '@tanstack/react-router'
import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { isInapplicableCodexBalanceQuery } from '@/features/connections/window-state'
import { PendingUsageReviews } from '@/features/usage-logs/components/pending-usage-reviews'
import {
  getRequestFacts,
  isRequestFailure,
} from '@/features/usage-logs/lib/request-facts'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { ROLE } from '@/lib/roles'
import { cn } from '@/lib/utils'

import type { OverviewData } from './use-overview-data'

const linkClassName =
  'underline underline-offset-3 hover:no-underline focus-visible:outline-2'

const disabledConnectionReminderDuration = 24 * 60 * 60 * 1000

type DisabledConnectionDismissal = {
  count: number
  expiresAt: number
}

function readDisabledConnectionDismissal(
  key: string
): DisabledConnectionDismissal | null {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return null
    const stored = JSON.parse(raw) as Partial<DisabledConnectionDismissal> | null
    const count = stored?.count
    const expiresAt = stored?.expiresAt
    const now = Date.now()
    if (
      typeof count === 'number' &&
      Number.isSafeInteger(count) &&
      count > 0 &&
      typeof expiresAt === 'number' &&
      Number.isSafeInteger(expiresAt) &&
      expiresAt > now &&
      expiresAt <= now + disabledConnectionReminderDuration
    ) {
      return { count, expiresAt }
    }
  } catch {
    // Treat unavailable or corrupt browser storage as a visible reminder.
  }
  return null
}

/**
 * Needs attention (design v2 home): one amber strip listing what to handle,
 * each item linking to the filtered place where it can be handled: disabled
 * connections, request failures in 24 hours (the same records the link
 * lists), requests without a usage report among the latest ones, failing
 * account samples and body capture being off. It takes no space when
 * nothing needs attention, except for the root operator, who always reaches
 * the pending settlement reviews here.
 */
export function OverviewAttention(props: { data: OverviewData }) {
  const { t } = useTranslation()
  const showLogs = useIsSidebarModuleVisible('/usage-logs/common')
  const showConnections = useIsSidebarModuleVisible('/connections')
  const showAccounts = useIsSidebarModuleVisible('/upstream-accounts')
  const showBodies = useIsSidebarModuleVisible('/full-content-logs')
  const rows = props.data.sample.isError
    ? undefined
    : props.data.sample.data?.rows
  const facts = rows?.map(getRequestFacts) ?? []
  // Request failures by the call records' `result=failed` rule: the exact
  // 24-hour total when it could be read, else those among the latest rows.
  const exactFailed = props.data.counts.isError
    ? null
    : (props.data.counts.data?.failed ?? null)
  const sampledFailed = rows?.filter(isRequestFailure).length ?? 0
  const failed = exactFailed ?? sampledFailed
  const usageMissing = facts.filter(
    (fact) => fact.completed && !fact.usageKnown
  ).length
  const connections = props.data.connections.data
  const disabled = connections ? connections.total - connections.enabled : 0
  const confirmedDisabled =
    props.data.canReadChannels &&
    showConnections &&
    props.data.connections.isSuccess
      ? disabled
      : null
  const storageKey = `myapi:overview:disabled-connections:v1:${props.data.user?.id ?? 'guest'}`
  const [dismissal, setDismissal] = useState(() =>
    readDisabledConnectionDismissal(storageKey)
  )

  const clearDismissal = useCallback(
    (expected: DisabledConnectionDismissal) => {
      setDismissal((current) => (current === expected ? null : current))
      try {
        if (localStorage.getItem(storageKey) === JSON.stringify(expected)) {
          localStorage.removeItem(storageKey)
        }
      } catch {
        // The reminder can still be restored in the current page.
      }
    },
    [storageKey]
  )

  useEffect(() => {
    if (!dismissal) return
    if (confirmedDisabled !== null && confirmedDisabled !== dismissal.count) {
      clearDismissal(dismissal)
      return
    }
    const delay = Math.max(0, dismissal.expiresAt - Date.now())
    const timer = window.setTimeout(() => clearDismissal(dismissal), delay)
    return () => window.clearTimeout(timer)
  }, [dismissal, confirmedDisabled, clearDismissal])

  useEffect(() => {
    return () => {
      toast.dismiss(storageKey)
    }
  }, [storageKey])

  function dismissDisabledConnections() {
    const next = {
      count: disabled,
      expiresAt: Date.now() + disabledConnectionReminderDuration,
    }
    setDismissal(next)
    let message = t('Disabled connection reminder hidden for 24 hours')
    try {
      localStorage.setItem(storageKey, JSON.stringify(next))
    } catch {
      message = t('Disabled connection reminder hidden on this page')
    }
    toast.info(message, {
      id: storageKey,
      action: {
        label: t('Undo'),
        onClick: () => clearDismissal(next),
      },
    })
  }

  const windows = props.data.upstream.accountsQuery.isError
    ? []
    : (props.data.upstream.accountsQuery.data?.items ?? [])
  const failingAccounts = new Set(
    windows
      .filter((item) => item.status === 'error' && !isInapplicableCodexBalanceQuery(item))
      .map((item) => item.channel_id)
  ).size
  const errorSearch = {
    type: ['5' as const],
    startTime: props.data.since * 1000,
    endTime: Date.now() + 3600 * 1000,
  }
  const root = props.data.user?.role === ROLE.SUPER_ADMIN

  const items: { id: string; link: ReactNode }[] = []
  if (
    props.data.canReadChannels &&
    showConnections &&
    disabled > 0 &&
    dismissal?.count !== disabled
  ) {
    items.push({
      id: 'connections',
      link: (
        <span className='inline-flex max-w-full items-center gap-1 align-middle'>
          <Link
            to='/connections'
            search={{ status: 'disabled' }}
            className={cn(linkClassName, 'min-w-0')}
          >
            {t('{{count}} connections are disabled', { count: disabled })}
          </Link>
          {confirmedDisabled !== null && props.data.user && (
            <Button
              type='button'
              variant='ghost'
              size='icon-sm'
              aria-label={t('Hide disabled connection reminder')}
              title={t('Hide disabled connection reminder')}
              onClick={dismissDisabledConnections}
            >
              <HugeiconsIcon icon={Cancel01Icon} aria-hidden='true' />
            </Button>
          )}
        </span>
      ),
    })
  }
  if (showLogs && failed > 0) {
    items.push({
      id: 'failed',
      link: (
        <Link
          to='/usage-logs/$section'
          params={{ section: 'common' }}
          search={{ ...errorSearch, result: 'failed' }}
          className={linkClassName}
        >
          {exactFailed === null
            ? t('{{count}} of the latest requests failed', { count: failed })
            : t('{{count}} requests failed in 24 hours', { count: failed })}
        </Link>
      ),
    })
  }
  if (showLogs && usageMissing > 0) {
    items.push({
      id: 'usage',
      link: (
        <Link
          to='/usage-logs/$section'
          params={{ section: 'common' }}
          search={errorSearch}
          className={linkClassName}
        >
          {t('{{count}} requests completed without a usage report', {
            count: usageMissing,
          })}
        </Link>
      ),
    })
  }
  if (showAccounts && failingAccounts > 0) {
    items.push({
      id: 'accounts',
      link: (
        <Link to='/upstream-accounts' className={linkClassName}>
          {t('Accounts with failed samples: {{count}}', {
            count: failingAccounts,
          })}
        </Link>
      ),
    })
  }
  if (showBodies && props.data.capture.capturing === false) {
    items.push({
      id: 'capture',
      link: (
        <Link to='/full-content-logs' className={linkClassName}>
          {t(
            'Body capture is off (FULL_CONTENT_LOG_ENABLED). New requests save no body.'
          )}
        </Link>
      ),
    })
  }

  let summary: ReactNode = null
  if (items.length > 0) {
    summary = (
      <strong className='font-semibold'>
        {t('{{count}} items need attention:', { count: items.length })}
      </strong>
    )
  } else if (props.data.sample.isError) {
    summary = t('Recent requests could not be checked.')
  } else if (root && props.data.sample.isPending) {
    summary = t('Loading...')
  } else if (root) {
    summary = t('Nothing needs attention right now.')
  }
  const reviews = showLogs && root
  if (summary === null && !reviews) return null
  const warning = items.length > 0 || props.data.sample.isError

  return (
    <section
      aria-label={t('Needs attention')}
      className={cn(
        'text-body flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 rounded-lg px-3.5 py-2.5',
        warning ? 'bg-warning-muted text-warning' : 'bg-muted text-foreground'
      )}
    >
      {warning && (
        <HugeiconsIcon
          icon={Alert02Icon}
          className='size-4 shrink-0'
          aria-hidden='true'
        />
      )}
      <p className='min-w-0 flex-1 basis-64 wrap-anywhere'>
        {summary}
        {items.map((item, index) => (
          <span key={item.id}>
            {index === 0 ? ' ' : ' · '}
            {item.link}
          </span>
        ))}
      </p>
      {reviews && <PendingUsageReviews />}
    </section>
  )
}
