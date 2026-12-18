/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { ChevronDown, KeyRound, Settings2, WalletCards } from 'lucide-react'
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useForm, type SubmitErrorHandler } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { DateTimePicker } from '@/components/datetime-picker'
import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
  sideDrawerSwitchItemClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useStatus } from '@/hooks/use-status'
import { getUserModels, getUserGroups } from '@/lib/api'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { cn } from '@/lib/utils'
import { isWriteErrorUnconfirmed, isWriteResponseUnconfirmed } from '@/lib/write-result'

import {
  createApiKey,
  updateApiKey,
  getApiKey,
  getTokenAutoGroups,
} from '../api'
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import { useKeyMaintenanceSession } from '../hooks/use-key-maintenance-session'
import {
  getApiKeyFormSchema,
  type ApiKeyFormValues,
  getApiKeyFormDefaultValues,
  transformFormDataToPayload,
  transformApiKeyToFormDefaults,
} from '../lib'
import {
  getAccessProfileDescription,
  getAccessProfileLabel,
  getAccessProfilePolicyHint,
  getPreservedAccessProfileOption,
} from '../lib/access-profile'
import type { ApiKey, ApiKeyUpdateData } from '../types'
import {
  ApiKeyGroupCombobox,
  type ApiKeyGroupOption,
} from './api-key-group-combobox'
import { useApiKeys } from './api-keys-provider'
import { AutoGroupOrderEditor } from './auto-group-order-editor'

type ApiKeyMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: ApiKey
  embeddedQuota?: boolean
  onManageQuota?: () => void
  onEditModelScope?: (key: ApiKey) => void
  onReviewSavedKeys?: (name: string) => Promise<void>
}

type UncertainKeyCreation = {
  name: string
  confirmedCount: number
  requestedCount: number
  lastConfirmedId?: number
  listOpened: boolean
}

function modelScopeModeLabel(enabled: boolean, models: string, t: TFunction) {
  if (!enabled) return t('No additional model limit')
  if (!models) return t('Block all models')
  return t('Only selected models')
}

export function ApiKeysMutateDrawer({
  open,
  onOpenChange,
  currentRow,
  embeddedQuota,
  onManageQuota,
  onEditModelScope,
  onReviewSavedKeys,
}: ApiKeyMutateDrawerProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isCurrentSession = useKeyMaintenanceSession()
  const isUpdate = !!currentRow
  const currentRowId = currentRow?.id
  const { triggerRefresh, configureKey } = useApiKeys()
  const { status, loading: statusLoading } = useStatus()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const submissionInFlight = useRef(false)
  const unresolvedCreation = useRef<UncertainKeyCreation | null>(null)
  const [creationReview, setCreationReview] = useState<UncertainKeyCreation | null>(null)
  const unresolvedEdits = useRef(new Set<number>())
  const [editReviewIds, setEditReviewIds] = useState<ReadonlySet<number>>(() => new Set())
  const [isReadingSavedEdit, setIsReadingSavedEdit] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const [confirmModelScope, setConfirmModelScope] = useState(false)
  const drawerGeneration = useRef(0)
  const openedQuotaVersion = useRef<string | undefined>(undefined)
  const openedMetadataFingerprint = useRef<string | undefined>(undefined)
  const openedModelScope = useRef<{
    enabled: boolean
    models: string
  } | null>(null)
  const quotaAttemptRef = useRef<{
    fingerprint: string
    requestId: string
  } | null>(null)
  const quotaAttemptTargetRef = useRef<string | null>(null)
  const [initializedTarget, setInitializedTarget] = useState<string | null>(
    null
  )
  const defaultUseAutoGroup = status?.default_use_auto_group === true

  // Fetch models
  const { data: modelsData } = useQuery({
    queryKey: ['user-models'],
    queryFn: getUserModels,
    enabled: open && !isUpdate,
    staleTime: 0,
  })

  // Fetch groups
  const {
    data: groupsData,
    isFetched: groupsFetched,
    isFetching: groupsFetching,
  } = useQuery({
    queryKey: ['user-groups'],
    queryFn: getUserGroups,
    enabled: open,
    staleTime: 0,
  })

  const {
    data: apiKeyData,
    isFetched: apiKeyFetched,
    isFetching: apiKeyFetching,
  } = useQuery({
    queryKey: ['api-key', currentRowId],
    queryFn: ({ signal }) => getApiKey(currentRowId ?? 0, signal, { disableDuplicate: true }),
    enabled: open && isUpdate && currentRowId !== undefined,
    staleTime: 0,
  })

  const {
    data: autoGroupsData,
    isFetched: autoGroupsFetched,
    isFetching: autoGroupsFetching,
  } = useQuery({
    queryKey: ['token-auto-groups'],
    queryFn: getTokenAutoGroups,
    enabled: open,
    staleTime: 0,
  })

  const models = modelsData?.data || []
  const accountTier = groupsData?.account_tier
  const persistedGroup = isUpdate
    ? (apiKeyData?.data?.group ?? currentRow?.group)
    : undefined
  const persistedAccessProfile = isUpdate
    ? (apiKeyData?.data?.access_profile ?? currentRow?.access_profile)
    : undefined
  const groups = useMemo<ApiKeyGroupOption[]>(() => {
    const options: ApiKeyGroupOption[] = Object.entries(
      groupsData?.data || {}
    ).map(([key, info]) => ({
      value: key,
      label: getAccessProfileLabel(key, info.profile, t),
      desc: [
        getAccessProfileDescription(key, info.profile, t),
        getAccessProfilePolicyHint(info.profile, t),
      ]
        .filter(Boolean)
        .join(' · '),
      ratio: info.ratio,
      profileId: info.profile?.id,
    }))
    const preserved = getPreservedAccessProfileOption(
      options,
      persistedGroup,
      persistedAccessProfile,
      t
    )
    if (preserved) options.push(preserved)
    return options
  }, [groupsData, persistedAccessProfile, persistedGroup, t])
  const backendHasAuto = groups.some((g) => g.value === 'auto')
  const availableAutoGroupNames = useMemo(
    () => groups.filter((group) => group.value !== 'auto').map((g) => g.value),
    [groups]
  )
  const globalAutoGroups = useMemo(() => {
    const available = new Set(availableAutoGroupNames)
    return (autoGroupsData?.data?.groups || []).filter((group) =>
      available.has(group)
    )
  }, [autoGroupsData, availableAutoGroupNames])
  const globalAutoGroupOptions = useMemo(() => {
    const groupsByValue = new Map(groups.map((group) => [group.value, group]))
    return globalAutoGroups.flatMap((group) => {
      const option = groupsByValue.get(group)
      // Keep the persisted group identifiers in the inherited order preview;
      // the picker itself uses the explanatory access-profile labels.
      return option ? [{ ...option, label: option.value }] : []
    })
  }, [globalAutoGroups, groups])
  const maxAutoGroups =
    Number.isInteger(autoGroupsData?.data?.max_count) &&
    Number(autoGroupsData?.data?.max_count) > 0
      ? Number(autoGroupsData?.data?.max_count)
      : 5
  const schema = useMemo(
    () => getApiKeyFormSchema(t, maxAutoGroups),
    [t, maxAutoGroups]
  )

  const form = useForm<ApiKeyFormValues>({
    resolver: zodResolver(schema),
    defaultValues: getApiKeyFormDefaultValues(defaultUseAutoGroup),
  })

  const openedBalance = useRef(0)
  const quotaDirty = Boolean(form.formState.dirtyFields.remain_quota_dollars)
  const formDirty = form.formState.isDirty
  const editNeedsReview = currentRowId !== undefined && editReviewIds.has(currentRowId)

  const resetFromSavedKey = useCallback((saved: ApiKey) => {
    openedBalance.current = saved.remain_quota
    openedQuotaVersion.current = saved.quota_version
    openedMetadataFingerprint.current = saved.metadata_fingerprint
    openedModelScope.current = {
      enabled: saved.model_limits_enabled,
      models: saved.model_limits ?? '',
    }
    form.reset(transformApiKeyToFormDefaults(saved, availableAutoGroupNames, maxAutoGroups))
  }, [form, availableAutoGroupNames, maxAutoGroups])

  useLayoutEffect(() => {
    return () => { drawerGeneration.current += 1 }
  }, [open, currentRowId])

  useEffect(() => {
    const target = open && isUpdate ? `update:${currentRowId}` : null
    if (quotaAttemptTargetRef.current !== target) {
      quotaAttemptRef.current = null
      quotaAttemptTargetRef.current = target
    }
  }, [currentRowId, isUpdate, open])

  // Load existing data when updating
  useEffect(() => {
    if (!open) {
      setInitializedTarget(null)
      setConfirmModelScope(false)
      openedQuotaVersion.current = undefined
      openedMetadataFingerprint.current = undefined
      openedModelScope.current = null
      return
    }
    if (
      !groupsFetched ||
      groupsFetching ||
      !autoGroupsFetched ||
      autoGroupsFetching
    ) {
      return
    }
    if (isUpdate && (!apiKeyFetched || apiKeyFetching)) return
    if (!isUpdate && statusLoading) return

    const target = isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
    if (initializedTarget === target) return
    if (isUpdate && currentRow) {
      if (apiKeyData?.success === true && apiKeyData.data?.id === currentRow.id) {
        resetFromSavedKey(apiKeyData.data)
        setInitializedTarget(target)
      }
    } else {
      form.reset(
        getApiKeyFormDefaultValues(defaultUseAutoGroup && backendHasAuto)
      )
      setInitializedTarget(target)
    }
  }, [
    open,
    isUpdate,
    currentRow,
    form,
    defaultUseAutoGroup,
    statusLoading,
    backendHasAuto,
    groupsFetched,
    groupsFetching,
    autoGroupsFetched,
    autoGroupsFetching,
    apiKeyData,
    apiKeyFetched,
    apiKeyFetching,
    resetFromSavedKey,
    initializedTarget,
  ])

  const formTarget =
    isUpdate && currentRow ? `update:${currentRow.id}` : 'create'
  const isFormInitialized = initializedTarget === formTarget
  const selectedGroup = form.watch('group')

  const syncAccessProfileId = (group: string) => {
    const option = groups.find((candidate) => candidate.value === group)
    form.setValue(
      'access_profile_id',
      option?.profileId || group || 'standard',
      {
        shouldDirty: true,
        shouldValidate: false,
      }
    )
  }

  // Correct group after groups load: if the form value is not in available groups, fall back
  useEffect(() => {
    if (groups.length === 0) return
    const currentGroup = selectedGroup
    if (currentGroup && !groups.some((g) => g.value === currentGroup)) {
      const fallback =
        groups.find((g) => g.value === 'default')?.value ??
        groups[0]?.value ??
        ''
      form.setValue('group', fallback)
      if (currentGroup === 'auto') {
        form.setValue('auto_groups', [])
        form.setValue('auto_groups_mode', 'inherit')
        form.setValue('cross_group_retry', false)
      }
    }
  }, [groups, form, selectedGroup])

  const save = async (data: ApiKeyFormValues, continueToModelScope = false) => {
    if (!open || !isFormInitialized || !isCurrentSession() || submissionInFlight.current ||
      (!isUpdate && unresolvedCreation.current) ||
      (currentRowId !== undefined && unresolvedEdits.current.has(currentRowId))) return
    submissionInFlight.current = true
    const generation = drawerGeneration.current
    setIsSubmitting(true)
    try {
      let basePayload = transformFormDataToPayload(data)
      if (isUpdate && openedModelScope.current) {
        basePayload = {
          ...basePayload,
          model_limits_enabled: openedModelScope.current.enabled,
          model_limits: openedModelScope.current.models,
        }
      }

      if (isUpdate && currentRow) {
        // Metadata edits must not write a stale balance back over consumption.
        // Keep the version captured with the form, even if its query refetches.
        let updatePayload: ApiKeyUpdateData
        const quotaEdit = embeddedQuota || (!data.unlimited_quota && quotaDirty)
        if (quotaEdit) {
          const quotaVersion = openedQuotaVersion.current
          const metadataFingerprint = openedMetadataFingerprint.current
          if (!quotaVersion || !metadataFingerprint) {
            toast.error(t(ERROR_MESSAGES.UPDATE_FAILED))
            return
          }
          const quotaPayload = {
            ...basePayload,
            remain_quota: data.unlimited_quota || !quotaDirty ? openedBalance.current : basePayload.remain_quota,
            id: currentRow.id,
            quota_version: quotaVersion,
            metadata_fingerprint: metadataFingerprint,
          }
          const fingerprint = JSON.stringify(quotaPayload)
          if (quotaAttemptRef.current?.fingerprint !== fingerprint) {
            quotaAttemptRef.current = {
              fingerprint,
              requestId: crypto.randomUUID().toLowerCase(),
            }
          }
          updatePayload = {
            ...quotaPayload,
            request_id: quotaAttemptRef.current.requestId,
          }
        } else {
          quotaAttemptRef.current = null
          updatePayload = {
            id: currentRow.id,
            name: basePayload.name,
            expired_time: basePayload.expired_time,
            unlimited_quota: basePayload.unlimited_quota,
            allow_ips: basePayload.allow_ips,
            group: basePayload.group,
            access_profile_id: basePayload.access_profile_id,
            auto_groups: basePayload.auto_groups,
            cross_group_retry: basePayload.cross_group_retry,
          }
        }
        const result = await updateApiKey(updatePayload, {
          skipErrorHandler: true,
          skipBusinessError: true,
          skipAuthRefresh: true,
        }).catch((error: unknown) => {
          if (!quotaEdit && isWriteErrorUnconfirmed(error)) return null
          throw error
        })
        if (!isCurrentSession()) return
        if (!quotaEdit && (isWriteResponseUnconfirmed(result) ||
          (result?.success === true && result.data?.id !== undefined && result.data.id !== currentRow.id))) {
          unresolvedEdits.current.add(currentRow.id)
          setEditReviewIds(new Set(unresolvedEdits.current))
          if (generation === drawerGeneration.current) setConfirmModelScope(false)
          return
        }
        if (generation !== drawerGeneration.current) {
          if (result?.success === true) triggerRefresh()
          return
        }
        if (result?.success) {
          quotaAttemptRef.current = null
          toast.success(t(SUCCESS_MESSAGES.API_KEY_UPDATED))
          triggerRefresh()
          if (embeddedQuota) {
            const saved = await getApiKey(currentRow.id, undefined, { disableDuplicate: true }).catch(() => null)
            if (!isCurrentSession() || generation !== drawerGeneration.current) return
            if (saved?.success && saved.data?.id === currentRow.id) {
              queryClient.setQueryData(['api-key', currentRow.id], saved)
              resetFromSavedKey(saved.data)
            } else {
              unresolvedEdits.current.add(currentRow.id)
              setEditReviewIds(new Set(unresolvedEdits.current))
            }
            return
          }
          if (continueToModelScope && onEditModelScope) {
            if (generation !== drawerGeneration.current) return
            const saved = result.data?.id === currentRow.id
              ? result
              : await getApiKey(currentRow.id)
            if (!isCurrentSession() || generation !== drawerGeneration.current) return
            if (saved.success && saved.data?.id === currentRow.id) {
              setConfirmModelScope(false)
              onEditModelScope(saved.data)
              return
            }
            toast.error(t(ERROR_MESSAGES.LOAD_FAILED))
            return
          }
          onOpenChange(false)
        } else {
          toast.error(result?.message || t(ERROR_MESSAGES.UPDATE_FAILED))
        }
      } else {
        // Create mode - handle batch creation
        const count = data.tokenCount || 1
        let successCount = 0
        let createdId: number | undefined

        for (let i = 0; i < count; i++) {
          if (!isCurrentSession()) return
          const name = i === 0 && data.name
            ? data.name
            : `${data.name || 'default'}-${Math.random().toString(36).slice(2, 8)}`
          const result = await createApiKey({ ...basePayload, name }, {
            skipErrorHandler: true,
            skipBusinessError: true,
            skipAuthRefresh: true,
          }).catch(() => null)
          if (!isCurrentSession()) return
          if (result === null || typeof result.success !== 'boolean') {
            const review = {
              name, confirmedCount: successCount, requestedCount: count,
              lastConfirmedId: createdId, listOpened: false,
            }
            unresolvedCreation.current = review
            setCreationReview(review)
            toast.error(t('Key creation result unknown'))
            return
          }
          if (result.success) {
            successCount++
            if (result.data?.id !== undefined) createdId = result.data.id
          } else {
            toast.error(result.message || t(ERROR_MESSAGES.CREATE_FAILED))
            break
          }
        }

        if (successCount > 0) {
          const message = t('Successfully created {{count}} API Key(s)', { count: successCount })
          if (createdId !== undefined && configureKey) {
            const id = createdId
            toast.success(message, {
              action: {
                label: successCount === 1 ? t('Configure this Key') : t('Configure Key #{{id}}', { id }),
                onClick: () => {
                  if (isCurrentSession()) configureKey(id)
                },
              },
            })
          } else {
            toast.success(message)
          }
          onOpenChange(false)
          triggerRefresh()
        }
      }
    } catch {
      if (isCurrentSession() && generation === drawerGeneration.current) toast.error(t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      submissionInFlight.current = false
      if (isCurrentSession()) setIsSubmitting(false)
    }
  }

  const reviewSavedEdit = async () => {
    if (!open || currentRowId === undefined || !unresolvedEdits.current.has(currentRowId) ||
      !isCurrentSession() || submissionInFlight.current) return
    const id = currentRowId
    const generation = drawerGeneration.current
    const isCurrentScope = () => isCurrentSession() && generation === drawerGeneration.current
    const queryKey = ['api-key', id]
    submissionInFlight.current = true
    setIsReadingSavedEdit(true)
    try {
      await queryClient.cancelQueries({ queryKey, exact: true })
      if (!isCurrentScope()) return
      const saved = await getApiKey(id, undefined, { isCurrentScope, skipErrorHandler: true, skipBusinessError: true })
      if (!isCurrentScope()) return
      if (saved.success !== true || saved.data?.id !== id) throw new Error('Saved Key unavailable')
      queryClient.setQueryData(queryKey, saved)
      resetFromSavedKey(saved.data)
      unresolvedEdits.current.delete(id)
      setEditReviewIds(new Set(unresolvedEdits.current))
      triggerRefresh()
    } catch {
      if (isCurrentScope()) toast.error(t(ERROR_MESSAGES.LOAD_FAILED))
    } finally {
      submissionInFlight.current = false
      if (isCurrentSession()) setIsReadingSavedEdit(false)
    }
  }

  const reviewSavedKeys = async () => {
    const review = unresolvedCreation.current
    if (!isCurrentSession() || !review || !onReviewSavedKeys) return
    try {
      await onReviewSavedKeys(review.name)
    } catch {
      if (isCurrentSession()) toast.error(t(ERROR_MESSAGES.LOAD_FAILED))
      return
    }
    if (!isCurrentSession() || unresolvedCreation.current !== review) return
    const opened = { ...review, listOpened: true }
    unresolvedCreation.current = opened
    setCreationReview(opened)
    triggerRefresh()
    onOpenChange(false)
  }

  const startFreshKey = () => {
    if (!isCurrentSession() || !unresolvedCreation.current?.listOpened) return
    unresolvedCreation.current = null
    setCreationReview(null)
    form.reset(getApiKeyFormDefaultValues(defaultUseAutoGroup && backendHasAuto))
  }

  const onInvalid: SubmitErrorHandler<ApiKeyFormValues> = () => {
    toast.error(t('Please fix the highlighted fields before saving'))
  }
  const onSubmit = form.handleSubmit((data) => save(data), onInvalid)

  const editModelScope = () => {
    const key = apiKeyData?.data
    if (!key || key.id !== currentRowId || !onEditModelScope || !isCurrentSession() ||
      submissionInFlight.current || unresolvedEdits.current.has(key.id)) return
    if (formDirty) {
      setConfirmModelScope(true)
      return
    }
    onEditModelScope(key)
  }

  const handleSetExpiry = (months: number, days: number, hours: number) => {
    if (months === 0 && days === 0 && hours === 0) {
      form.setValue('expired_time', undefined, { shouldDirty: true })
      return
    }

    const now = new Date()
    now.setMonth(now.getMonth() + months)
    now.setDate(now.getDate() + days)
    now.setHours(now.getHours() + hours)

    form.setValue('expired_time', now, { shouldDirty: true })
  }

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'
  const quotaLabel = tokensOnly
    ? t('Key quota (internal units)')
    : t('Key quota ({{currency}})', { currency: currencyLabel })
  const quotaPlaceholder = tokensOnly
    ? t('Enter internal quota units')
    : t('Enter quota in {{currency}}', { currency: currencyLabel })
  const autoGroupsMode = form.watch('auto_groups_mode')
  const unlimitedQuota = form.watch('unlimited_quota')
  const displayedModelScope = isUpdate
    ? {
        enabled:
          apiKeyData?.data?.model_limits_enabled ??
          currentRow?.model_limits_enabled ??
          false,
        models:
          apiKeyData?.data?.model_limits ?? currentRow?.model_limits ?? '',
      }
    : null

  const quotaSection = (
      <SideDrawerSection>
        <SideDrawerSectionHeader
          title={t('Quota Settings')}
          description={t(
            'Internal quota is a price-converted allowance, not a count of actual input and output tokens.'
          )}
          icon={<WalletCards className='size-4' />}
          iconTone='success'
        />
        {!unlimitedQuota && (
          <FormField
            control={form.control}
            name='remain_quota_dollars'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{quotaLabel}</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    type='number'
                    step={tokensOnly ? 1 : 0.01}
                    placeholder={quotaPlaceholder}
                    onChange={(e) =>
                      field.onChange(
                        Number.parseFloat(e.target.value) || 0
                      )
                    }
                  />
                </FormControl>
                <FormDescription>
                  {tokensOnly
                    ? t('Enter internal quota units')
                    : t('Enter the quota amount in {{currency}}', {
                        currency: currencyLabel,
                      })}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        )}

        <FormField
          control={form.control}
          name='unlimited_quota'
          render={({ field }) => (
            <FormItem className={sideDrawerSwitchItemClassName()}>
              <div className='flex flex-col gap-0.5'>
                <FormLabel className='text-sm'>
                  {t('No ordinary quota cap')}
                </FormLabel>
                <FormDescription className='text-xs'>
                  {t(
                    'Only the ordinary Key quota cap is removed. Model access, strict budgets and account safety thresholds still apply.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </FormItem>
          )}
        />
      </SideDrawerSection>
  )

  if (embeddedQuota) {
    if (editNeedsReview) {
      return <Button disabled={isReadingSavedEdit} onClick={() => void reviewSavedEdit()}>{t('Read saved setting')}</Button>
    }
    if (!isFormInitialized) {
      return apiKeyFetched && !apiKeyFetching
        ? <p role='alert'>{t(ERROR_MESSAGES.LOAD_FAILED)}</p>
        : <p role='status'>{t('Loading...')}</p>
    }
    return (
      <Form {...form}>
        <form onSubmit={onSubmit} className='space-y-3 rounded-lg border p-4'>
          <fieldset disabled={isSubmitting} className='min-w-0'>
            {quotaSection}
          </fieldset>
          <Button type='submit' disabled={isSubmitting || !formDirty}>
            {isSubmitting ? t('Saving...') : t('Save changes')}
          </Button>
        </form>
      </Form>
    )
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(v) => {
        if (!v) quotaAttemptRef.current = null
        onOpenChange(v)
        if (!v) {
          form.reset()
        }
      }}
    >
      <SheetContent
        className={sideDrawerContentClassName('max-w-none sm:!max-w-[620px] [&_[data-slot=button]]:min-h-11 [&_[data-slot=button]]:min-w-11 [&_[data-slot=input]]:min-h-11 [&_[data-slot=select-trigger]]:min-h-11 [&_[data-slot=native-select]]:min-h-11 [&_[data-slot=checkbox]]:after:-inset-3.5 [&_[data-slot=radio-group-item]]:after:-inset-3.5 [&_[data-slot=sheet-close]]:min-h-11 [&_[data-slot=sheet-close]]:min-w-11')}
      >
        <SheetHeader className={sideDrawerHeaderClassName()}>
          <SheetTitle>
            {isUpdate ? t('Update API Key') : t('Create API Key')}
          </SheetTitle>
          <SheetDescription>
            {isUpdate
              ? t('Update the API key by providing necessary info.')
              : t('Add a new API key by providing necessary info.')}
          </SheetDescription>
        </SheetHeader>
        {!isUpdate && creationReview && (
          <Alert className='mx-4 max-h-[40vh] w-auto shrink-0 overflow-y-auto'>
            <AlertTitle>{t('Key creation result unknown')}</AlertTitle>
            <AlertDescription>
              <p className='wrap-anywhere'>
                {t('Check whether the Key named {{name}} is in the saved list.', { name: creationReview.name })}
              </p>
              <p>{t('{{confirmed}} of {{requested}} Keys confirmed', {
                confirmed: creationReview.confirmedCount, requested: creationReview.requestedCount,
              })}</p>
              <div className='flex flex-wrap gap-2'>
                <Button
                  type='button'
                  variant='outline'
                  onClick={reviewSavedKeys}
                  disabled={!onReviewSavedKeys}
                >
                  {t('Review saved Keys')}
                </Button>
                {creationReview.lastConfirmedId !== undefined && configureKey && (
                  <Button type='button' variant='outline' onClick={() => {
                    const id = unresolvedCreation.current?.lastConfirmedId
                    if (isCurrentSession() && id !== undefined) {
                      triggerRefresh()
                      onOpenChange(false)
                      configureKey(id)
                    }
                  }}>
                    {t('Configure Key #{{id}}', { id: creationReview.lastConfirmedId })}
                  </Button>
                )}
                {creationReview.listOpened && (
                  <Button type='button' variant='outline' onClick={startFreshKey}>
                    {t('Start a new Key')}
                  </Button>
                )}
              </div>
            </AlertDescription>
          </Alert>
        )}
        {editNeedsReview && (
          <Alert className='mx-4 w-auto shrink-0'>
            <AlertDescription className='wrap-anywhere'>
              <p>{t('Save result unknown. Read the saved value before trying again.')}</p>
              <Button type='button' variant='outline' disabled={isReadingSavedEdit} onClick={() => void reviewSavedEdit()}>
                {isReadingSavedEdit ? t('Loading...') : t('Read saved setting')}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        <Form {...form}>
          <form
            id='api-key-form'
            onSubmit={onSubmit}
            aria-busy={!isFormInitialized}
            inert={!isFormInitialized || isSubmitting || editNeedsReview || (!isUpdate && creationReview !== null) ? true : undefined}
            className={sideDrawerFormClassName('gap-5')}
          >
            <SideDrawerSection>
              <SideDrawerSectionHeader
                title={t('Basic Information')}
                description={t('Set API key basic information')}
                icon={<KeyRound className='size-4' />}
                iconTone='info'
              />
              <FormField
                control={form.control}
                name='name'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Name')}</FormLabel>
                    <FormControl>
                      <Input {...field} placeholder={t('Enter a name')} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              <FormField
                control={form.control}
                name='group'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Access profile')}</FormLabel>
                    <FormDescription>
                      {t(
                        'This is the API key access profile, not your account level. It controls routing, eligible channels, and billing rules for this key.'
                      )}
                    </FormDescription>
                    {accountTier && (
                      <div className='bg-muted/45 text-muted-foreground mt-2 rounded-lg border px-3 py-2 text-xs'>
                        <span className='text-foreground font-medium'>
                          {t('Your account tier')}: {accountTier.label}
                        </span>
                        {accountTier.description && (
                          <span className='mt-0.5 block'>
                            {accountTier.description}
                          </span>
                        )}
                      </div>
                    )}
                    <FormControl>
                      <ApiKeyGroupCombobox
                        options={groups}
                        value={field.value}
                        onValueChange={(group) => {
                          field.onChange(group)
                          syncAccessProfileId(group)
                          if (group === 'auto') {
                            form.setValue('cross_group_retry', true, {
                              shouldDirty: true,
                            })
                            return
                          }
                          form.setValue('cross_group_retry', false, {
                            shouldDirty: true,
                          })
                        }}
                        placeholder={t('Select a group')}
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />

              {selectedGroup === 'auto' && (
                <FormField
                  control={form.control}
                  name='auto_groups'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Auto group order')}</FormLabel>
                      <FormDescription>
                        {t(
                          'Choose and order the groups this API key will try.'
                        )}
                      </FormDescription>
                      <FormControl>
                        <AutoGroupOrderEditor
                          value={field.value}
                          mode={autoGroupsMode}
                          options={groups}
                          globalOptions={globalAutoGroupOptions}
                          maxCount={maxAutoGroups}
                          onChange={(value) => {
                            form.setValue('auto_groups_mode', value.mode, {
                              shouldDirty: true,
                              shouldValidate: false,
                            })
                            form.setValue(
                              'auto_groups',
                              value.groups.slice(0, maxAutoGroups),
                              {
                                shouldDirty: true,
                                shouldValidate: true,
                              }
                            )
                          }}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}

              {selectedGroup === 'auto' && (
                <FormField
                  control={form.control}
                  name='cross_group_retry'
                  render={({ field }) => (
                    <FormItem className={sideDrawerSwitchItemClassName()}>
                      <div className='flex flex-col gap-0.5'>
                        <FormLabel className='text-sm'>
                          {t('Cross-group retry')}
                        </FormLabel>
                        <FormDescription className='line-clamp-2 text-xs sm:line-clamp-none'>
                          {t(
                            'When enabled, if channels in the current group fail, it will try channels in the next group in order.'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={!!field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
              )}

              <FormField
                control={form.control}
                name='expired_time'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Expiration Time')}</FormLabel>
                    <div className='grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center'>
                      <FormControl>
                        <DateTimePicker
                          value={field.value}
                          onChange={field.onChange}
                          placeholder={t('Never expires')}
                          className='min-w-0 [&_input[type=time]]:w-24 sm:[&_input[type=time]]:w-32'
                        />
                      </FormControl>
                      <div className='grid grid-cols-4 gap-2 sm:flex'>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-auto min-h-11 min-w-0 px-2 py-2 text-xs wrap-anywhere whitespace-normal sm:px-3 sm:text-sm'
                          onClick={() => handleSetExpiry(0, 0, 0)}
                        >
                          {t('Never')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-auto min-h-11 min-w-0 px-2 py-2 text-xs wrap-anywhere whitespace-normal sm:px-3 sm:text-sm'
                          onClick={() => handleSetExpiry(1, 0, 0)}
                        >
                          {t('1 Month')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-auto min-h-11 min-w-0 px-2 py-2 text-xs wrap-anywhere whitespace-normal sm:px-3 sm:text-sm'
                          onClick={() => handleSetExpiry(0, 1, 0)}
                        >
                          {t('1 Day')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-auto min-h-11 min-w-0 px-2 py-2 text-xs wrap-anywhere whitespace-normal sm:px-3 sm:text-sm'
                          onClick={() => handleSetExpiry(0, 0, 1)}
                        >
                          {t('1 Hour')}
                        </Button>
                      </div>
                    </div>
                    <FormMessage />
                  </FormItem>
                )}
              />

              {!isUpdate && (
                <FormField
                  control={form.control}
                  name='tokenCount'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Quantity')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min='1'
                          placeholder={t('Number of keys to create')}
                          onChange={(e) =>
                            field.onChange(
                              Number.parseInt(e.target.value, 10) || 1
                            )
                          }
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Create multiple API keys at once (random suffix will be added to names)'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            </SideDrawerSection>

            {isUpdate && onManageQuota ? (
              <Button type='button' variant='outline' disabled={formDirty || isSubmitting || editNeedsReview} onClick={onManageQuota}>
                <WalletCards /> {t('Usage budgets')}
              </Button>
            ) : quotaSection}

            <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
              <SideDrawerSection>
                <CollapsibleTrigger
                  render={
                    <button
                      type='button'
                      className='hover:bg-muted/40 flex w-full items-center gap-3 rounded-md py-1.5 text-left transition-colors'
                    />
                  }
                >
                  <SideDrawerSectionHeader
                    className='flex-1'
                    title={t('Advanced Settings')}
                    description={t('Set API key access restrictions')}
                    icon={<Settings2 className='size-4' />}
                  />
                  <ChevronDown
                    className={cn(
                      'text-muted-foreground size-4 shrink-0 transition-transform',
                      advancedOpen && 'rotate-180'
                    )}
                  />
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className='flex flex-col gap-4 pt-2'>
                    {isUpdate ? (
                      <div className='border-primary/20 bg-primary/5 dark:bg-primary/10 space-y-3 rounded-lg border p-3'>
                        <div>
                          <p className='font-medium'>{t('Model scope')}</p>
                          <p className='text-muted-foreground mt-1 text-sm'>
                            {modelScopeModeLabel(
                              displayedModelScope?.enabled ?? false,
                              displayedModelScope?.models ?? '',
                              t
                            )}
                          </p>
                        </div>
                        {displayedModelScope?.models ? (
                          <div>
                            <p className='text-muted-foreground text-xs font-medium'>
                              {t('Stored model IDs')}
                            </p>
                            <div className='bg-background mt-1 rounded-md border px-2.5 py-2'>
                              <p className='font-mono text-xs break-all whitespace-pre-wrap'>
                                {displayedModelScope.models}
                              </p>
                            </div>
                          </div>
                        ) : null}
                        {onEditModelScope && (
                          <Button
                            type='button'
                            variant='outline'
                            className='h-auto min-h-11 w-full min-w-0 wrap-anywhere whitespace-normal sm:w-auto'
                            disabled={!isFormInitialized || isSubmitting || editNeedsReview}
                            onClick={editModelScope}
                          >
                            {t('Edit model scope')}
                          </Button>
                        )}
                        {confirmModelScope && (
                          <Alert>
                            <AlertTitle>{t('Unsaved changes')}</AlertTitle>
                            <AlertDescription>
                              <p>{t('Save your changes before choosing models for this Key.')}</p>
                              <div className='mt-3 flex flex-wrap gap-2'>
                                <Button
                                  type='button'
                                  disabled={isSubmitting || editNeedsReview}
                                  onClick={form.handleSubmit((data) => save(data, true), onInvalid)}
                                >
                                  {t('Save and continue')}
                                </Button>
                                <Button
                                  type='button'
                                  variant='outline'
                                  disabled={isSubmitting}
                                  onClick={() => setConfirmModelScope(false)}
                                >
                                  {t('Keep editing')}
                                </Button>
                              </div>
                            </AlertDescription>
                          </Alert>
                        )}
                      </div>
                    ) : (
                      <FormField
                        control={form.control}
                        name='model_limits'
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('Model Limits')}</FormLabel>
                            <FormControl>
                              <MultiSelect
                                options={models.map((m) => ({
                                  label: m,
                                  value: m,
                                }))}
                                selected={field.value}
                                onChange={field.onChange}
                                placeholder={t(
                                  'Select models (empty for allow all)'
                                )}
                              />
                            </FormControl>
                            <FormDescription>
                              {t(
                                'New Keys use no additional model limit when this list is empty.'
                              )}
                            </FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    )}

                    <FormField
                      control={form.control}
                      name='allow_ips'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>
                            {t('IP Whitelist (supports CIDR)')}
                          </FormLabel>
                          <FormControl>
                            <Textarea
                              {...field}
                              className='min-h-20 resize-none'
                              placeholder={t(
                                'One IP per line (empty for no restriction)'
                              )}
                              rows={3}
                            />
                          </FormControl>
                          <FormDescription>
                            {t(
                              'Do not over-trust this feature. IP may be spoofed. Please use with nginx, CDN and other gateways.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </div>
                </CollapsibleContent>
              </SideDrawerSection>
            </Collapsible>
          </form>
        </Form>
        <SheetFooter className={sideDrawerFooterClassName()}>
          <SheetClose
            render={
              <Button
                variant='outline'
                className='h-auto min-h-11 w-full min-w-0 py-2 wrap-anywhere whitespace-normal sm:w-auto'
              />
            }
          >
            {t('Close')}
          </SheetClose>
          <Button
            type='button'
            onClick={onSubmit}
            disabled={!isFormInitialized || isSubmitting || editNeedsReview || (!isUpdate && creationReview !== null)}
            className='h-auto min-h-11 w-full min-w-0 py-2 wrap-anywhere whitespace-normal sm:w-auto'
          >
            {isSubmitting ? t('Saving...') : t('Save changes')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
