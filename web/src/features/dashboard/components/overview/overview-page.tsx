/*
Copyright (C) 2026 ForceMind

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or any later
version.
*/
import { Key01Icon, PlusSignIcon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { getRouteApi, Link } from '@tanstack/react-router'
import { useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { getRequestFacts } from '@/features/usage-logs/lib/request-facts'
import { useMediaQuery } from '@/hooks/use-media-query'
import { useConfirmedFundingMode } from '@/hooks/use-personal-workbench-mode'
import { useProductEdition } from '@/hooks/use-product-edition'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { useStatus } from '@/hooks/use-status'
import { hasPermission } from '@/lib/admin-permissions'
import { CONSOLE_MOBILE_QUERY } from '@/lib/console-layout'
import { gatewayClientAddresses } from '@/lib/gateway-address'
import { linkButtonClassName } from '@/lib/link-button'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { useDashboardContentVisibility } from '../../hooks/use-status-data'
import {
  buildKeyNodes,
  hourlyBuckets,
  medianSeconds,
  selectionFromSearch,
  tightestWindowByConnection,
  trafficBy,
  type FlowSelection,
} from '../../lib/overview-flow'
import { useOverviewRoutingReturn } from '../../lib/overview-routing-return'
import { FlowBoard, type FlowColumnState } from '../flow-board/flow-board'
import {
  GatewayCoreCard,
  type GatewayAddress,
} from '../flow-board/gateway-core-card'
import { AccessStartPanel } from './access-start-panel'
import { AnnouncementsPanel } from './announcements-panel'
import { ApiInfoPanel } from './api-info-panel'
import { FAQPanel } from './faq-panel'
import { OverviewAttention } from './overview-attention'
import { OverviewRecentRequests } from './overview-recent-requests'
import { PerformanceHealthPanel } from './performance-health-panel'
import { SavedWindowsOverview } from './saved-windows-overview'
import { SummaryCards } from './summary-cards'
import { UptimePanel } from './uptime-panel'
import { useOverviewData } from './use-overview-data'

const route = getRouteApi('/_authenticated/dashboard/$section')
const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '[::1]', '::1'])

function columnState(query: {
  isPending: boolean
  isError: boolean
}): FlowColumnState {
  if (query.isError) return 'error'
  return query.isPending ? 'loading' : 'ready'
}

/**
 * Overview (design v2 2.3, direction 3 "flow"): what needs attention, the
 * flow board (API Keys -> gateway -> upstream connections) and the latest
 * requests, filtered by the selected node. The selection lives in the URL
 * (`?key=` or `?connection=`). Funds appear only when the server has
 * confirmed a commercial funding mode; site content only where the edition
 * provides it.
 */
export function OverviewPage() {
  const user = useAuthStore((state) => state.auth.user)
  const sessionId = useAuthStore((state) => state.auth.session?.sid ?? null)
  if (!user) return null
  // A different account or session starts from empty state.
  return <OverviewSession key={`${user.id}:${user.role}:${sessionId ?? ''}`} />
}

function OverviewSession() {
  const { t } = useTranslation()
  const search = route.useSearch()
  const navigate = route.useNavigate()
  const data = useOverviewData()
  const edition = useProductEdition()
  const { status, confirmed: statusConfirmed, error: statusError } = useStatus()
  const fundingMode = useConfirmedFundingMode()
  const visibility = useDashboardContentVisibility()
  const mobile = useMediaQuery(CONSOLE_MOBILE_QUERY)
  const showKeys = useIsSidebarModuleVisible('/keys')
  const showConnections = useIsSidebarModuleVisible('/connections')
  const showAccounts = useIsSidebarModuleVisible('/upstream-accounts')
  const requestsRef = useRef<HTMLElement>(null)
  const overviewRef = useRef<HTMLDivElement>(null)
  const selection = selectionFromSearch(search)
  const flowExpanded =
    search.flow === 'expanded' ||
    (search.flow !== 'collapsed' && selection !== null)
  const setFlowExpanded = (expanded: boolean) => {
    void navigate({
      search: (previous) => ({
        ...previous,
        flow: expanded ? 'expanded' : 'collapsed',
      }),
      replace: true,
      resetScroll: false,
      state: (previous) => previous,
    })
  }
  const lite = edition.edition === 'lite'
  const routingToolsEnabled =
    !lite && statusConfirmed && data.canReadChannels && showConnections
  const captureRoutingReturn = useOverviewRoutingReturn({
    enabled: routingToolsEnabled,
    pending:
      !lite &&
      showConnections &&
      !statusError &&
      (!statusConfirmed ||
        data.upstream.selfQuery.isFetching ||
        (data.canReadChannels &&
          (data.connections.isPending || data.connections.isFetching))),
    failed: data.connections.isError,
    items: data.connections.data?.items,
    root: overviewRef,
  })
  const isAdmin = data.isAdmin
  const canAddConnection =
    showConnections &&
    isAdmin &&
    hasPermission(data.user, 'channel', 'read') &&
    hasPermission(data.user, 'channel', 'write')
  const siteContent = edition.capabilities.site_content
  const showFunds = fundingMode === 'enabled' || fundingMode === 'retirement'
  const contentPanels = [
    siteContent && visibility.apiInfo && <ApiInfoPanel key='api-info' />,
    siteContent && visibility.announcements && (
      <AnnouncementsPanel key='announcements' />
    ),
    siteContent && visibility.faq && <FAQPanel key='faq' />,
    siteContent && visibility.uptimeKuma && <UptimePanel key='uptime' />,
  ].filter(Boolean)

  const sample = data.sample.isError ? undefined : data.sample.data
  const rows = sample?.rows
  const viewerId = data.user?.id
  const keyNodes = useMemo(
    () => buildKeyNodes(data.keys.data ?? [], rows, viewerId),
    [data.keys.data, rows, viewerId]
  )
  const connectionTraffic = useMemo(
    () => (rows ? trafficBy(rows, (row) => row.channel) : undefined),
    [rows]
  )
  const windows = useMemo(
    () =>
      tightestWindowByConnection(
        data.upstream.accountsQuery.isError
          ? []
          : (data.upstream.accountsQuery.data?.items ?? [])
      ),
    [data.upstream.accountsQuery.isError, data.upstream.accountsQuery.data]
  )
  const buckets = useMemo(() => {
    if (!sample) return null
    // A truncated sample only reaches back to its oldest row.
    const oldest = sample.rows.at(-1)?.created_at
    const coverageStart =
      sample.truncated && oldest !== undefined ? oldest : data.since
    return hourlyBuckets(sample.rows, Date.now() / 1000, coverageStart)
  }, [sample, data.since])

  // Exact 24-hour request failures over exact 24-hour request records, the
  // same failures the attention link lists.
  const counts = data.counts.isError ? undefined : data.counts.data
  const failureRate =
    counts && counts.failed !== null && counts.requests > 0
      ? counts.failed / counts.requests
      : null
  const usageMissing = rows?.filter((row) => {
    const facts = getRequestFacts(row)
    return facts.completed && !facts.usageKnown
  }).length
  const duration = rows
    ? medianSeconds(rows.map((row) => row.use_time))
    : undefined
  const clientAddress = gatewayClientAddresses(
    status?.server_address,
    window.location.origin
  )
  const address: GatewayAddress = {
    baseUrl: clientAddress.openAI,
    source: clientAddress.source === 'setting' ? 'server' : 'current',
  }
  const version =
    typeof status?.version === 'string' && status.version
      ? status.version
      : t('Version not provided')
  const meta = [edition.edition === 'lite' ? 'Lite' : 'Full', version]
  if (edition.edition === 'lite') {
    meta.push(
      LOOPBACK_HOSTS.has(window.location.hostname)
        ? t('Opened on this computer')
        : t('Opened over the network')
    )
  }
  if (usageMissing) {
    meta.push(t('Usage not provided: {{count}}', { count: usageMissing }))
  }

  let caption = t('Node counts come from the latest requests in 24 hours.')
  if (rows) {
    caption = sample?.truncated
      ? t(
          'Node counts come from the latest {{count}} requests; older ones in 24 hours are not counted.',
          { count: rows.length }
        )
      : t('Node counts cover all {{count}} requests in 24 hours.', {
          count: rows.length,
        })
  } else if (data.sample.isError) {
    caption = t('Request counts are unknown: call records could not be read.')
  }

  const select = (next: FlowSelection | null) => {
    void navigate({
      search: (previous) => ({
        ...previous,
        key: next?.kind === 'key' ? next.id : undefined,
        connection: next?.kind === 'connection' ? next.id : undefined,
      }),
      resetScroll: false,
    })
    // On a phone the table is below the whole pipe; bring it into view.
    if (next && mobile) {
      requestsRef.current?.scrollIntoView({ block: 'start' })
    }
  }

  let selectionLabel = ''
  if (selection?.kind === 'key') {
    const name =
      keyNodes.find((node) => node.id === selection.id)?.name ||
      `#${selection.id}`
    selectionLabel = t('Key: {{name}}', { name })
  } else if (selection) {
    const name =
      data.connections.data?.items.find((item) => item.id === selection.id)
        ?.name ||
      rows?.find((row) => row.channel === selection.id)?.channel_name ||
      `#${selection.id}`
    selectionLabel = t('Upstream: {{name}}', { name })
  }

  // Keep incomplete sources visible before the optional flow details. These
  // are the existing observers; opening the disclosure starts no new query.
  const unavailableSources: string[] = []
  if (data.upstream.selfQuery.isPending) {
    unavailableSources.push(t('Checking account access...'))
  } else if (data.upstream.selfQuery.isError) {
    unavailableSources.push(t('Account access could not be verified.'))
  }
  if (data.keys.isPending) {
    unavailableSources.push(t('Loading API Keys...'))
  } else if (data.keys.isError) {
    unavailableSources.push(t('API Keys could not be loaded.'))
  } else if (data.keys.data?.length === 0) {
    unavailableSources.push(t('No API Keys yet'))
  }
  if (data.sample.isPending) {
    unavailableSources.push(t('Loading recent requests...'))
  } else if (data.sample.isError) {
    unavailableSources.push(t('Unable to load recent requests'))
  }
  if (data.counts.isPending) {
    unavailableSources.push(t('Loading 24-hour request counts...'))
  } else if (data.counts.isError) {
    unavailableSources.push(t('24-hour request counts are unavailable.'))
  } else if (data.counts.data?.failed === null) {
    unavailableSources.push(t('Failure count is unavailable.'))
  }
  if (
    !data.sample.isPending &&
    !data.sample.isError &&
    duration === undefined
  ) {
    unavailableSources.push(t('Request timing is unknown.'))
  }
  if (data.canReadChannels && showConnections) {
    if (data.connections.isPending) {
      unavailableSources.push(t('Loading connections...'))
    } else if (data.connections.isError) {
      unavailableSources.push(t('Connections could not be loaded.'))
    } else if (data.connections.data?.total === 0) {
      unavailableSources.push(t('No upstream connections yet'))
    }
    if (data.upstream.accountsQuery.isPending) {
      unavailableSources.push(t('Loading saved account windows...'))
    } else if (data.upstream.accountsQuery.isError) {
      unavailableSources.push(t('Account windows could not be read'))
    }
  }
  if (data.capture.canRead && data.capture.capturing === undefined) {
    unavailableSources.push(t('Body capture status is unknown.'))
  }
  const hasReadFailure =
    data.keys.isError ||
    data.sample.isError ||
    data.counts.isError ||
    data.counts.data?.failed === null ||
    data.upstream.selfQuery.isError ||
    (data.canReadChannels &&
      (data.connections.isError || data.upstream.accountsQuery.isError)) ||
    (data.capture.canRead && data.capture.query.isError)

  const flowBoard = (
    <FlowBoard
      caption={caption}
      selection={selection}
      onSelect={select}
      keys={{
        nodes: keyNodes,
        state: columnState(data.keys),
        onRetry: () => void data.keys.refetch(),
        createAction: showKeys && (
          <Link
            to='/keys'
            data-myapi-button=''
            className={linkButtonClassName({ size: 'sm' })}
          >
            {t('Create API Key')}
          </Link>
        ),
      }}
      connections={
        data.canReadChannels && showConnections
          ? {
              items: data.connections.data?.items ?? [],
              total: data.connections.data?.total ?? 0,
              windows,
              windowsError: data.upstream.accountsQuery.isError,
              onRetryWindows: () => void data.upstream.accountsQuery.refetch(),
              traffic: connectionTraffic,
              state: columnState(data.connections),
              onRetry: () => void data.connections.refetch(),
              tools: routingToolsEnabled
                ? { onOpenRouting: captureRoutingReturn }
                : undefined,
              addAction: canAddConnection && (
                <Link
                  to='/connections'
                  data-myapi-button=''
                  className={linkButtonClassName({ size: 'sm' })}
                >
                  {t('Add connection')}
                </Link>
              ),
            }
          : null
      }
      core={
        <GatewayCoreCard
          address={address}
          requests={
            data.counts.isError ? null : (data.counts.data?.requests ?? null)
          }
          requestsLoading={data.counts.isPending}
          failureRate={failureRate}
          medianSeconds={duration}
          sampleLoading={data.sample.isPending}
          buckets={buckets}
          meta={meta}
        />
      }
    />
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Overview')}</SectionPageLayout.Title>
      <SectionPageLayout.Description>
        {lite
          ? t(
              'Set up a connection, choose an API Key, then configure your client.'
            )
          : t(
              'Who calls, through the gateway, to which upstream. Select a node to filter the requests below.'
            )}
      </SectionPageLayout.Description>
      <SectionPageLayout.Actions>
        {!lite && canAddConnection && (
          <Link
            to='/connections'
            data-myapi-button=''
            className={linkButtonClassName({ variant: 'outline' })}
          >
            <HugeiconsIcon
              icon={PlusSignIcon}
              data-icon='inline-start'
              aria-hidden='true'
            />
            {t('Add connection')}
          </Link>
        )}
        {!lite && showKeys && (
          <Link
            to='/keys'
            data-myapi-button=''
            className={linkButtonClassName()}
          >
            <HugeiconsIcon
              icon={Key01Icon}
              data-icon='inline-start'
              aria-hidden='true'
            />
            {t('Create API Key')}
          </Link>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div
          ref={overviewRef}
          className='flex min-w-0 flex-col gap-5'
          data-testid='overview'
        >
          <OverviewAttention key={data.user?.id} data={data} />
          {lite ? (
            <>
              <AccessStartPanel
                address={address}
                canReadConnections={data.canReadChannels && showConnections}
                canAddConnection={canAddConnection}
                showKeys={showKeys}
              />
              <section
                aria-label={t('Saved data status')}
                className='flex min-w-0 flex-col gap-3'
              >
                {unavailableSources.length > 0 && (
                  <div
                    className={cn(
                      'text-caption rounded-lg p-3',
                      hasReadFailure
                        ? 'bg-warning-muted text-warning'
                        : 'bg-muted text-muted-foreground'
                    )}
                    role='status'
                  >
                    <ul className='flex min-w-0 flex-wrap gap-x-4 gap-y-1'>
                      {unavailableSources.map((source) => (
                        <li key={source}>{source}</li>
                      ))}
                    </ul>
                    <Button
                      variant='outline'
                      size='sm'
                      className='mt-2 h-auto min-h-11 whitespace-normal'
                      onClick={() => {
                        setFlowExpanded(true)
                        if (data.keys.isError) {
                          void data.keys.refetch()
                        }
                        if (data.sample.isError) {
                          void data.sample.refetch()
                        }
                        if (
                          data.counts.isError ||
                          data.counts.data?.failed === null
                        ) {
                          void data.counts.refetch()
                        }
                        if (data.upstream.selfQuery.isError) {
                          void data.upstream.selfQuery.refetch()
                        }
                        if (data.canReadChannels && data.connections.isError) {
                          void data.connections.refetch()
                        }
                        if (
                          data.canReadChannels &&
                          data.upstream.accountsQuery.isError
                        ) {
                          void data.upstream.accountsQuery.refetch()
                        }
                        if (
                          data.capture.canRead &&
                          data.capture.query.isError
                        ) {
                          void data.capture.query.refetch()
                        }
                      }}
                    >
                      {hasReadFailure
                        ? t('View details and retry')
                        : t('View data details')}
                    </Button>
                  </div>
                )}
                {data.canReadChannels &&
                  showConnections &&
                  !data.upstream.accountsQuery.isPending && (
                    <SavedWindowsOverview
                      windows={
                        data.upstream.accountsQuery.isError
                          ? []
                          : (data.upstream.accountsQuery.data?.items ?? [])
                      }
                      windowsKnown={
                        !data.upstream.accountsQuery.isError &&
                        data.upstream.accountsQuery.isSuccess
                      }
                      incomplete={
                        data.upstream.accountsQuery.data?.source_complete ===
                          false ||
                        data.upstream.accountsQuery.data?.items_complete ===
                          false
                      }
                      connections={
                        data.connections.isError
                          ? []
                          : (data.connections.data?.items ?? [])
                      }
                      showAccounts={showAccounts}
                      now={Date.now() / 1000}
                    />
                  )}
              </section>
              <Collapsible open={flowExpanded} onOpenChange={setFlowExpanded}>
                <CollapsibleTrigger
                  render={<Button variant='outline' />}
                  className='mb-3 h-auto min-h-11 max-w-full whitespace-normal'
                >
                  {t('Request flow and statistics')}
                </CollapsibleTrigger>
                <CollapsibleContent keepMounted>{flowBoard}</CollapsibleContent>
              </Collapsible>
            </>
          ) : (
            flowBoard
          )}
          <OverviewRecentRequests
            ref={requestsRef}
            data={data}
            selection={selection}
            selectionLabel={selectionLabel}
            onClearSelection={() => select(null)}
          />
          {showFunds && <SummaryCards />}
          {isAdmin && edition.capabilities.perf_metrics && (
            <PerformanceHealthPanel />
          )}
          {contentPanels.length > 0 && (
            <div className='grid min-w-0 gap-4 lg:grid-cols-2'>
              {contentPanels}
            </div>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
