import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { type ReactNode, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SummaryDisclosure } from '@/components/summary-disclosure'
import { Button } from '@/components/ui/button'
import {
  Sheet as Dialog,
  SheetContent as DialogContent,
  SheetDescription as DialogDescription,
  SheetFooter as DialogFooter,
  SheetHeader as DialogHeader,
  SheetTitle as DialogTitle,
} from '@/components/ui/sheet'
import { TokenBudgetEvidence } from '@/features/usage-logs/components/token-budget-evidence'
import { UsageReviewForm } from '@/features/usage-logs/components/usage-review-form'
import { UsageSettlementStatus } from '@/features/usage-logs/components/usage-settlement-status'
import { canReconcileUsageReview } from '@/features/usage-logs/usage-review-api'
import { useAuthStore } from '@/stores/auth-store'

import { useKeyMaintenanceSession } from '../hooks/use-key-maintenance-session'
import { percentageToBasisPoints } from '../lib/token-budget-schema'
import {
  createTokenBudgetOperationId,
  getTokenBudget,
  writeTokenBudget,
  type TokenBudgetCommand,
} from '../token-budget-api'
import {
  TokenBudgetCancelForm,
  TokenBudgetPolicyForm,
} from './token-budget-forms'

export function TokenBudgetDialog(props: {
  tokenId: number
  quotaEditor?: ReactNode
  onClose: () => void
}) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const role = useAuthStore((state) => state.auth.user?.role)
  const sessionId = useAuthStore((state) => state.auth.session?.sid ?? null)
  if (!userId || role === undefined) return null
  return (
    <TokenBudgetSession
      key={`${userId}:${role}:${sessionId}:${props.tokenId}`}
      tokenId={props.tokenId}
      quotaEditor={props.quotaEditor}
      userId={userId}
      role={role}
      sessionId={sessionId}
      onClose={props.onClose}
    />
  )
}

function TokenBudgetSession(props: {
  tokenId: number
  quotaEditor?: ReactNode
  userId: number
  role: number
  sessionId: string | null
  onClose: () => void
}) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const isCurrentSession = useKeyMaintenanceSession()
  const queryKey = [
    'token-budget',
    props.userId,
    props.role,
    props.sessionId,
    props.tokenId,
  ] as const
  const sending = useRef(false)
  const operation = useRef<TokenBudgetCommand | null>(null)
  const writeRequest = useRef<AbortController | null>(null)
  const [locked, setLocked] = useState(false)
  useEffect(
    () => () => {
      writeRequest.current?.abort()
      writeRequest.current = null
    },
    []
  )
  const query = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      if (!isCurrentSession()) throw new Error('Session changed')
      const view = await getTokenBudget(props.tokenId, signal)
      if (!isCurrentSession() || signal.aborted) {
        throw new Error('Session changed')
      }
      return view
    },
    enabled: !locked,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchInterval: (state) =>
      !locked && state.state.data?.pending ? 5000 : false,
  })
  const mutation = useMutation({
    mutationFn: async (command: TokenBudgetCommand) => {
      const user = useAuthStore.getState().auth.user
      if (!isCurrentSession() || user?.role !== 100) {
        throw new Error('Session changed')
      }
      if (command.kind === 'recover') {
        const current =
          client.getQueryData<Awaited<ReturnType<typeof getTokenBudget>>>(
            queryKey
          )
        const review = current?.review
        if (
          user.role !== 100 ||
          query.isError ||
          !current?.pending ||
          current.pending.request_id !== command.body.request_id ||
          (command.body.action === 'reconcile' &&
            (!review || !canReconcileUsageReview(review))) ||
          (command.body.action === 'cancel_not_sent' &&
            !!review?.settlement_status &&
            review.settlement_status !== 'none')
        ) {
          throw new Error('Usage review is not available')
        }
      }
      const controller = new AbortController()
      writeRequest.current = controller
      try {
        const view = await writeTokenBudget(
          props.tokenId,
          command,
          controller.signal
        )
        if (!isCurrentSession() || controller.signal.aborted) {
          throw new Error('Session changed')
        }
        return view
      } finally {
        if (writeRequest.current === controller) writeRequest.current = null
      }
    },
    retry: false,
    // Budget errors are rendered inline and must not outlive this session.
    onError: () => undefined,
    onSuccess: (data) => {
      if (!isCurrentSession()) return
      client.setQueryData(queryKey, data)
      operation.current = null
      setLocked(false)
    },
    onSettled: () => {
      if (!isCurrentSession()) return
      sending.current = false
    },
  })
  const submit = (command: TokenBudgetCommand) => {
    if (sending.current || !isCurrentSession()) return
    if (!operation.current) operation.current = command
    sending.current = true
    setLocked(true)
    mutation.mutate(operation.current)
  }
  const data = query.data
  const strict = data?.capabilities?.strict || data?.policy.enabled
  const fee = data?.capabilities?.fee || data?.policy.fee_enabled
  const threshold = data?.capabilities?.threshold || data?.policy.account_threshold_enabled
  const pending = data?.pending
  const busy = mutation.isPending || query.isFetching
  const automaticSettlement =
    !!data?.review?.settlement_status &&
    data.review.settlement_status !== 'none'
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !sending.current && isCurrentSession()) props.onClose()
      }}
    >
      <DialogContent
        className='flex h-dvh max-h-dvh w-full max-w-none flex-col gap-0 overflow-hidden rounded-none p-0 sm:max-w-[620px] [&_[data-slot=button]]:min-h-11 [&_[data-slot=button]]:min-w-11 [&_[data-slot=input]]:min-h-11 [&_[data-slot=select-trigger]]:min-h-11 [&_[data-slot=native-select]]:min-h-11 [&_[data-slot=checkbox]]:after:-inset-3.5 [&_[data-slot=radio-group-item]]:after:-inset-3.5 [&_[data-slot=dialog-close]]:min-h-11 [&_[data-slot=dialog-close]]:min-w-11'
        showCloseButton={!mutation.isPending}
      >
        <DialogHeader className='min-w-0 shrink-0 border-b px-4 py-3 pr-16 sm:px-6 sm:py-4 sm:pr-16'>
          <DialogTitle className='pr-12'>
            {t('API Key usage budgets')}
          </DialogTitle>
          <DialogDescription>{t('Existing quota limits remain active.')}</DialogDescription>
        </DialogHeader>
        <section role='region' tabIndex={0} aria-label={t('Usage budget task')} className='flex min-h-0 min-w-0 flex-1 flex-col gap-2 overflow-y-auto overscroll-contain px-4 py-3 [overflow-wrap:anywhere] sm:gap-4 sm:px-6 sm:py-5'>
        {data?.policy.user_id === props.userId && props.quotaEditor}
        {(strict || fee || threshold) && <section
          aria-label={t('Budget types and scope')}
          className='bg-primary/5 flex min-w-0 flex-col gap-1 rounded-md border p-2 text-sm sm:gap-2 sm:p-3'
        >
          {strict && fee && <p>
            {t(
              'Strict Token and USD budgets apply to this Key and can be enabled together.'
            )}
          </p>}
          {threshold && <p>
            {t(
              'Codex account thresholds check upstream account windows before a request. They are not per-Key percentage budgets and cannot be combined with strict Token or USD budgets.'
            )}
          </p>}
          <p className='text-muted-foreground text-xs'>
            {t(
              'Saving a budget does not qualify every model or request. The server checks the selected route, request fields and usage evidence.'
            )}
          </p>
        </section>}
        {(strict || fee) && !data?.policy.account_threshold_enabled && (
          <>
            <p className='text-muted-foreground text-xs'>
              {t('Actual input plus output tokens. Cache and reasoning are already included.')}
            </p>
            <p className='text-muted-foreground text-xs'>
              {t('Official OpenAI Responses')}: max_output_tokens
            </p>
            <p className='text-muted-foreground text-xs'>
              {t('Official OpenAI Chat')} · {t('Exact Match')}: gpt-6.1-sol ·
              max_completion_tokens
            </p>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Chat reserves 1,050,000 total tokens for input and completion, including reasoning. This is a conservative bound, not measured usage or a tokenizer estimate. Even a small request can fail if the remaining budget cannot cover this bound.'
              )}
            </p>
            <SummaryDisclosure summary={t('Supported request fields')} contentClassName='text-xs'>
              <p className='mt-2 font-mono break-words'>
                Responses: model, input, instructions, max_output_tokens,
                stream, store, service_tier
              </p>
              <p className='mt-2 font-mono break-words'>
                Chat: model, messages, max_completion_tokens, n, stream,
                stream_options, store, service_tier
              </p>
              <p className='mt-2'>
                {t(
                  'Responses requires explicit max_output_tokens. Chat requires explicit max_completion_tokens from 1 to 128,000 and n omitted or 1; streaming requires stream_options.include_usage=true.'
                )}
              </p>
              <p className='mt-2'>
                {t(
                  'Chat USD budgets require service_tier=default, exact published short/long prices frozen at dispatch, and explicit cache-read and cache-write usage counters, including zero. Missing evidence retains the reservation for review.'
                )}
              </p>
              <p className='mt-2'>
                {t(
                  'Tools, images, external context, free or per-call pricing, and subscription channels are not supported by this strict mode.'
                )}
              </p>
            </SummaryDisclosure>
          </>
        )}
        {data && ((data.policy.enabled && !data.capabilities?.strict) ||
          (data.policy.fee_enabled && !data.capabilities?.fee) ||
          (data.policy.account_threshold_enabled && !data.capabilities?.threshold)) && (
          <p role='status' className='text-destructive text-sm'>{t('Unsupported active rules can only be disabled.')}</p>
        )}
        {data && !strict && !fee && !threshold && (
          <p className='text-muted-foreground text-sm'>{t('No compatible budget rules for this Key.')}</p>
        )}
        <SummaryDisclosure summary={t('Budget accounting details')}>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Token counts are tracked while Token or USD budgets are enabled; USD costs only while fee budgets are enabled. Account thresholds do not track per-key usage. Earlier usage is not backfilled.'
            )}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t(
              'USD cost is calculated from actual classified tokens and the frozen published official price. It is not a provider invoice.'
            )}
          </p>
        </SummaryDisclosure>
        {query.isError && <p role='alert'>{t('Operation failed')}</p>}
        {!data && !query.isError && <p role='status'>{t('Loading...')}</p>}
        {data && (
          <>
            {threshold && <section className='min-w-0 space-y-2 rounded-md border p-3 text-sm'>
              <p>
                {t('Account safety threshold')}:{' '}
                {data.policy.account_threshold_enabled
                  ? t('Enabled')
                  : t('Disabled')}
              </p>
              <dl className='grid grid-cols-2 gap-2'>
                <div>
                  <dt>{t('Minimum remaining percentage')}</dt>
                  <dd>{data.policy.account_min_remaining_bps / 100}%</dd>
                </div>
                <div>
                  <dt>{t('Maximum observation age (seconds)')}</dt>
                  <dd>{data.policy.account_max_age_seconds}</dd>
                </div>
              </dl>
              {data.policy.account_threshold_enabled && (
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Native Codex only. Each account window must have fresh evidence above this threshold before dispatch. Missing, expired or reset observations block the account.'
                  )}
                </p>
              )}
            </section>}
            {(strict || fee || data.policy.used > 0 || data.policy.reserved > 0) && <dl className='grid min-w-0 grid-cols-3 gap-2 text-sm'>
              <div className='min-w-0'>
                <dt>{t('Used tokens')}</dt>
                <dd className='font-medium break-all'>
                  {data.policy.used.toLocaleString()}
                </dd>
              </div>
              <div className='min-w-0'>
                <dt>{t('Reserved tokens')}</dt>
                <dd className='font-medium break-all'>
                  {data.policy.reserved.toLocaleString()}
                </dd>
              </div>
              <div className='min-w-0'>
                <dt>
                  {t('Token total limit')}
                  {!data.policy.enabled && ` (${t('Disabled')})`}
                </dt>
                <dd className='font-medium break-all'>
                  {data.policy.limit.toLocaleString()}
                </dd>
              </div>
            </dl>}
            {(fee || /[1-9]/.test(data.policy.fee_used_usd + data.policy.fee_reserved_usd)) && <dl className='grid min-w-0 grid-cols-3 gap-2 text-sm'>
              <div className='min-w-0'>
                <dt>{t('Used USD')}</dt>
                <dd className='font-medium break-all'>
                  {data.policy.fee_used_usd}
                </dd>
              </div>
              <div className='min-w-0'>
                <dt>{t('Reserved USD')}</dt>
                <dd className='font-medium break-all'>
                  {data.policy.fee_reserved_usd}
                </dd>
              </div>
              <div className='min-w-0'>
                <dt>
                  {t('USD total limit')}
                  {!data.policy.fee_enabled && ` (${t('Disabled')})`}
                </dt>
                <dd className='font-medium break-all'>
                  {data.policy.fee_limit_usd}
                </dd>
              </div>
            </dl>}

            {pending && (
              <section className='min-w-0 space-y-2 rounded-md border p-3'>
                {automaticSettlement ? (
                  <UsageSettlementStatus
                    status={data.review?.settlement_status}
                  />
                ) : (
                  <p className='font-medium'>
                    {pending.state === 'usage_unknown'
                      ? t('Usage pending review')
                      : t('Processing...')}
                  </p>
                )}
                <p className='text-xs break-words'>
                  {t('Model')}: {pending.model_name}
                </p>
                <p className='font-mono text-xs break-all'>
                  {pending.request_id}
                </p>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Further requests remain paused until this reservation is resolved.'
                  )}
                </p>
                <TokenBudgetEvidence evidence={pending} />
                {props.role === 100 &&
                  !query.isError &&
                  !automaticSettlement &&
                  pending.state === 'prepared' && (
                    <TokenBudgetCancelForm
                      key={pending.request_id}
                      busy={busy}
                      locked={locked}
                      onSubmit={(value) =>
                        submit({
                          kind: 'recover',
                          body: {
                            request_id: pending.request_id,
                            action: 'cancel_not_sent',
                            evidence_reference: value.evidence,
                            confirmed_reliable_evidence: true,
                          },
                        })
                      }
                    />
                  )}
                {props.role === 100 &&
                  !query.isError &&
                  pending.state !== 'prepared' &&
                  data.review &&
                  canReconcileUsageReview(data.review) && (
                    <UsageReviewForm
                      key={JSON.stringify([
                        pending.request_id,
                        data.review.settlement_status,
                        data.review.decision,
                        data.review.actual_quota,
                        data.review.token_budget?.actual_input,
                        data.review.token_budget?.actual_output,
                        data.review.token_budget?.actual_fee_usd,
                      ])}
                      review={data.review}
                      requireTokenCounts
                      requireFee={pending.fee_enabled}
                      busy={busy}
                      locked={locked}
                      onSubmit={(value) =>
                        submit({
                          kind: 'recover',
                          body: {
                            request_id: pending.request_id,
                            action: 'reconcile',
                            evidence_reference: value.evidence,
                            confirmed_reliable_evidence: true,
                            actual_quota: Number(value.amount),
                            actual_input_tokens: Number(value.input),
                            actual_output_tokens: Number(value.output),
                            ...(value.requiresFee
                              ? { actual_fee_usd: value.feeUSD }
                              : {}),
                          },
                        })
                      }
                    />
                  )}
              </section>
            )}
            {props.role === 100 && !pending && (strict || fee || threshold) && (
              <TokenBudgetPolicyForm
                key={data.policy.revision}
                capabilities={data.capabilities}
                policy={data.policy}
                busy={busy}
                locked={locked}
                onSubmit={(value) =>
                  submit({
                    kind: 'policy',
                    body: {
                      id: createTokenBudgetOperationId(),
                      expected_revision: data.policy.revision,
                      enabled: value.enabled,
                      limit: Number(value.limit),
                      confirmed: true,
                      account_threshold: {
                        enabled: value.accountThresholdEnabled,
                        minimum_remaining_bps: percentageToBasisPoints(
                          value.minimumRemainingPercent
                        ),
                        max_age_seconds: Number(value.maxAgeSeconds),
                      },
                      fee: {
                        enabled: value.feeEnabled,
                        limit_usd: value.feeLimit,
                      },
                    },
                  })
                }
              />
            )}
            {props.role !== 100 && (
              <p className='text-muted-foreground text-xs'>
                {t('Only Root can change budgets or reconcile usage.')}
              </p>
            )}
          </>
        )}
        {mutation.isError && (
          <p role='alert' className='text-destructive text-sm'>
            {t(
              'The outcome may already be saved. Retry the same request or close and refresh.'
            )}
          </p>
        )}
        </section>
        <DialogFooter role='group' aria-label={t('Actions')} className='m-0 shrink-0 flex-row flex-wrap justify-end rounded-none px-4 py-4 sm:px-6'>
          <Button
            className='min-h-11'
            variant='outline'
            disabled={busy || locked}
            onClick={() => {
              if (!isCurrentSession()) return
              void query.refetch()
            }}
          >
            {t('Refresh')}
          </Button>
          <Button
            className='min-h-11'
            variant='outline'
            disabled={mutation.isPending}
            onClick={() => {
              if (!sending.current && isCurrentSession()) props.onClose()
            }}
          >
            {t('Close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
