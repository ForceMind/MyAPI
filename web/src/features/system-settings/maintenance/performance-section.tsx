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
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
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
import { Progress } from '@/components/ui/progress'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { getSystemOptions } from '../api'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { isCurrentSettingsFrame, useSettingsReloadScope } from '../components/settings-page-scope'
import { SettingsSection } from '../components/settings-section'
import { preserveSettingsEdits, useResetForm } from '../hooks/use-reset-form'
import { getOptionValue } from '../hooks/use-system-options'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'

import { LiveMonitor, type CPUOverload } from './LiveMonitor'

/**
 * IMPORTANT: react-hook-form 7 interprets dotted `name` strings as nested
 * paths. If we declare the schema with literal flat keys like
 * `'performance_setting.disk_cache_enabled'`, the form state diverges from
 * what zod validates and saves silently turn into no-ops. So we model the
 * form internally with proper nested objects and only flatten back to the
 * server-side key format right before persisting.
 */
const perfSchema = z.object({
  performance_setting: z.object({
    disk_cache_enabled: z.boolean(),
    disk_cache_threshold_mb: z.coerce.number().min(1),
    disk_cache_max_size_mb: z.coerce.number().min(100),
    disk_cache_path: z.string(),
    monitor_enabled: z.boolean(),
    monitor_cpu_threshold: z.coerce.number().min(0),
    monitor_memory_threshold: z.coerce.number().min(0).max(100),
    monitor_disk_threshold: z.coerce.number().min(0).max(100),
  }),
})

type PerfFormInput = z.input<typeof perfSchema>
type PerfFormValues = z.output<typeof perfSchema>

type FlatPerfDefaults = {
  'performance_setting.disk_cache_enabled': boolean
  'performance_setting.disk_cache_threshold_mb': number
  'performance_setting.disk_cache_max_size_mb': number
  'performance_setting.disk_cache_path': string
  'performance_setting.monitor_enabled': boolean
  'performance_setting.monitor_cpu_threshold': number
  'performance_setting.monitor_memory_threshold': number
  'performance_setting.monitor_disk_threshold': number
}

const buildFormDefaults = (defaults: FlatPerfDefaults): PerfFormInput => ({
  performance_setting: {
    disk_cache_enabled: defaults['performance_setting.disk_cache_enabled'],
    disk_cache_threshold_mb:
      defaults['performance_setting.disk_cache_threshold_mb'],
    disk_cache_max_size_mb:
      defaults['performance_setting.disk_cache_max_size_mb'],
    disk_cache_path: defaults['performance_setting.disk_cache_path'] ?? '',
    monitor_enabled: defaults['performance_setting.monitor_enabled'],
    monitor_cpu_threshold:
      defaults['performance_setting.monitor_cpu_threshold'],
    monitor_memory_threshold:
      defaults['performance_setting.monitor_memory_threshold'],
    monitor_disk_threshold:
      defaults['performance_setting.monitor_disk_threshold'],
  },
})

const normalizeFormValues = (values: PerfFormInput): FlatPerfDefaults => ({
  'performance_setting.disk_cache_enabled':
    values.performance_setting.disk_cache_enabled,
  'performance_setting.disk_cache_threshold_mb':
    Number(values.performance_setting.disk_cache_threshold_mb),
  'performance_setting.disk_cache_max_size_mb':
    Number(values.performance_setting.disk_cache_max_size_mb),
  'performance_setting.disk_cache_path':
    values.performance_setting.disk_cache_path ?? '',
  'performance_setting.monitor_enabled':
    values.performance_setting.monitor_enabled,
  'performance_setting.monitor_cpu_threshold':
    Number(values.performance_setting.monitor_cpu_threshold),
  'performance_setting.monitor_memory_threshold':
    Number(values.performance_setting.monitor_memory_threshold),
  'performance_setting.monitor_disk_threshold':
    Number(values.performance_setting.monitor_disk_threshold),
})

type OptionKey = keyof FlatPerfDefaults
type SettingsTab = 'overload' | 'cache'
const tabFields = {
  overload: [
    'performance_setting.monitor_enabled',
    'performance_setting.monitor_cpu_threshold',
    'performance_setting.monitor_memory_threshold',
    'performance_setting.monitor_disk_threshold',
  ],
  cache: [
    'performance_setting.disk_cache_enabled',
    'performance_setting.disk_cache_threshold_mb',
    'performance_setting.disk_cache_max_size_mb',
    'performance_setting.disk_cache_path',
  ],
} satisfies Record<SettingsTab, OptionKey[]>

function formatBytes(bytes: number, decimals = 2): string {
  if (!bytes || Number.isNaN(bytes)) return '0 Bytes'
  if (bytes === 0) return '0 Bytes'
  if (bytes < 0) return `-${formatBytes(-bytes, decimals)}`
  const k = 1024
  const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(Math.abs(bytes)) / Math.log(k))
  if (i < 0 || i >= sizes.length) return `${bytes} Bytes`
  return `${Number.parseFloat((bytes / Math.pow(k, i)).toFixed(decimals))} ${
    sizes[i]
  }`
}

interface Props {
  defaultValues: FlatPerfDefaults
}

type PerformanceStats = {
  cpu_overloads?: CPUOverload[]
  cache_stats?: {
    current_disk_usage_bytes: number
    disk_cache_max_bytes: number
    active_disk_files: number
    disk_cache_hits: number
    current_memory_usage_bytes: number
    active_memory_buffers: number
    memory_cache_hits: number
  }
  disk_space_info?: {
    total: number
    free: number
    used: number
    used_percent: number
  }
  memory_stats?: {
    alloc: number
    total_alloc: number
    sys: number
    num_gc: number
    num_goroutine: number
  }
  disk_cache_info?: {
    path: string
    file_count: number
    total_size: number
  }
  config?: {
    is_running_in_container: boolean
  }
}

export function PerformanceSection(props: Props) {
  const canMonitor = useAuthStore((state) => state.auth.user?.role === ROLE.SUPER_ADMIN)
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [tab, setTab] = useState(canMonitor ? 'live' : 'overload')
  const [savingTab, setSavingTab] = useState<SettingsTab | null>(null)
  const [unverified, setUnverified] = useState<Partial<Record<SettingsTab, OptionKey>>>({})
  const [saveFailures, setSaveFailures] = useState<Partial<Record<SettingsTab, boolean>>>({})
  const [maintenancePending, setMaintenancePending] = useState(false)
  const maintenanceFlight = useRef(false)
  const [stats, setStats] = useState<PerformanceStats | null>(null)
  const [statsError, setStatsError] = useState('')
  const [statsLoading, setStatsLoading] = useState(false)
  const statsRead = useRef(0)
  const frame = useSettingsReloadScope()
  const identity = useAuthStore((state) => `${state.auth.user?.id ?? null}:${state.auth.user?.role ?? 0}:${state.auth.session?.sid ?? null}`)
  const actor = useRef(identity)
  const alive = useRef(true)
  const saveFlight = useRef(false)
  useLayoutEffect(() => {
    alive.current = true
    return () => { alive.current = false; statsRead.current += 1 }
  }, [])
  const isCurrent = useCallback(() => alive.current && isCurrentSettingsFrame(frame, actor.current), [frame])
  const cacheCleanupFlight = useRef(false)
  const [cacheCleanupPending, setCacheCleanupPending] = useState(false)
  const [cacheCleanupError, setCacheCleanupError] = useState('')
  const [cleanupOpen, setCleanupOpen] = useState(false)

  const formDefaults = useMemo(
    () => buildFormDefaults(props.defaultValues),
    [props.defaultValues]
  )

  const form = useForm<PerfFormInput, unknown, PerfFormValues>({
    resolver: zodResolver(perfSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)

  const baselineRef = useRef<FlatPerfDefaults>(props.defaultValues)
  const baselineSerializedRef = useRef<string>(
    JSON.stringify(props.defaultValues)
  )

  useEffect(() => {
    const serialized = JSON.stringify(props.defaultValues)
    if (serialized === baselineSerializedRef.current) return
    baselineRef.current = props.defaultValues
    baselineSerializedRef.current = serialized
  }, [props.defaultValues, form])

  const fetchStats = useCallback(async () => {
    if (!isCurrent()) return
    const read = ++statsRead.current
    setStatsLoading(true)
    setStatsError('')
    try {
      const res = await api.get('/api/performance/stats')
      if (!isCurrent() || read !== statsRead.current) return
      if (!res.data.success || !res.data.data) throw new Error(res.data.message || t('Unable to load performance statistics'))
      setStats(res.data.data)
    } catch (cause: unknown) {
      if (!isCurrent() || read !== statsRead.current) return
      setStats(null)
      setStatsError(cause instanceof Error ? cause.message : t('Unable to load performance statistics'))
    } finally {
      if (isCurrent() && read === statsRead.current) setStatsLoading(false)
    }
  }, [t, isCurrent])

  useEffect(() => {
    fetchStats()
  }, [fetchStats])

  function applySavedOptions(
    savedOptions: Partial<FlatPerfDefaults>,
    submitted: PerfFormInput,
    accepted: OptionKey[]
  ) {
    const comparison = buildFormDefaults(baselineRef.current)
    for (const key of accepted) {
      const field = key.slice('performance_setting.'.length) as keyof PerfFormInput['performance_setting']
      Object.assign(comparison.performance_setting, { [field]: submitted.performance_setting[field] })
    }
    baselineRef.current = { ...baselineRef.current, ...savedOptions }
    const saved = buildFormDefaults(baselineRef.current)
    const next = preserveSettingsEdits(saved, comparison, form.getValues())
    form.reset(saved)
    form.reset(next, { keepDefaultValues: true })
  }

  async function readOption(key: OptionKey) {
    try {
      const response = await getSystemOptions()
      if (!isCurrent() || !response.success || !Array.isArray(response.data)) return
      const option = response.data.find((entry) => entry.key === key)
      if (typeof option?.value !== 'string') return
      const baseline = baselineRef.current[key]
      if (typeof baseline === 'boolean' && !['true', 'false', '1', '0'].includes(option.value)) return
      if (typeof baseline === 'number' && (!option.value.trim() || !Number.isFinite(Number(option.value)))) return
      return getOptionValue([option], baselineRef.current)[key]
    } catch {
      return
    }
  }

  async function reread(section: SettingsTab) {
    const key = unverified[section]
    if (!key || saveFlight.current || !isCurrent()) return
    saveFlight.current = true
    setSavingTab(section)
    try {
      const observed = await readOption(key)
      if (!isCurrent() || observed === undefined) return
      applySavedOptions({ [key]: observed }, form.getValues(), [])
      setUnverified((pending) => ({ ...pending, [section]: undefined }))
    } finally {
      saveFlight.current = false
      if (isCurrent()) setSavingTab(null)
    }
  }

  const onSubmit = async (section: SettingsTab) => {
    if (saveFlight.current || unverified[section] || !isCurrent()) return
    saveFlight.current = true
    setSavingTab(section)
    setSaveFailures((failures) => ({ ...failures, [section]: false }))
    try {
      const enabled = section === 'cache'
        ? form.getValues('performance_setting.disk_cache_enabled')
        : form.getValues('performance_setting.monitor_enabled')
      const fields = enabled ? tabFields[section] : tabFields[section].slice(0, 1)
      const valid = await form.trigger(fields, { shouldFocus: true })
      if (!valid || !isCurrent()) return
      const submitted = structuredClone(form.getValues())
      const normalized = normalizeFormValues(submitted)
      const changedKeys = fields.filter((key) => normalized[key] !== baselineRef.current[key])
      if (changedKeys.length === 0) {
        toast.info(t('No changes to save'))
        return
      }

      const savedOptions: Partial<FlatPerfDefaults> = {}
      const accepted: OptionKey[] = []
      for (const key of changedKeys) {
        if (!isCurrent()) return
        try {
          await updateOption.mutateAsync({ key, value: normalized[key] })
        } catch {
          if (!isCurrent()) return
          const observed = await readOption(key)
          if (!isCurrent()) return
          if (observed === undefined) {
            setUnverified((pending) => ({ ...pending, [section]: key }))
          } else {
            Object.assign(savedOptions, { [key]: observed })
            if (observed === normalized[key]) accepted.push(key)
          }
          setSaveFailures((failures) => ({ ...failures, [section]: true }))
          break
        }
        if (!isCurrent()) return
        Object.assign(savedOptions, { [key]: normalized[key] })
        accepted.push(key)
      }
      applySavedOptions(savedOptions, submitted, accepted)
      if (section === 'cache') void fetchStats()
    } finally {
      saveFlight.current = false
      if (isCurrent()) setSavingTab(null)
    }
  }

  const clearDiskCache = async () => {
    if (cacheCleanupFlight.current || maintenanceFlight.current || !isCurrent()) return
    cacheCleanupFlight.current = true
    setCacheCleanupPending(true)
    setCacheCleanupError('')
    try {
      const res = await api.delete('/api/performance/disk_cache', { skipAuthRefresh: true })
      if (!isCurrent()) return
      if (res.data.success) {
        setCleanupOpen(false)
        toast.success(t('Disk cache cleared'))
        fetchStats()
      } else {
        setCacheCleanupError(res.data.message || t('Cleanup failed'))
      }
    } catch {
      if (!isCurrent()) return
      setCacheCleanupError(t('Cleanup failed'))
      toast.error(t('Cleanup failed'))
    } finally {
      cacheCleanupFlight.current = false
      if (isCurrent()) setCacheCleanupPending(false)
    }
  }

  const runMaintenance = async (action: 'reset_stats' | 'gc') => {
    if (maintenanceFlight.current || cacheCleanupFlight.current || !isCurrent()) return
    maintenanceFlight.current = true
    setMaintenancePending(true)
    const failureMessage = action === 'reset_stats' ? t('Reset failed') : t('GC execution failed')
    try {
      const res = await api.post('/api/performance/' + action, undefined, { skipAuthRefresh: true })
      if (!isCurrent()) return
      if (!res.data.success) {
        toast.error(res.data.message || failureMessage)
        return
      }
      toast.success(action === 'reset_stats' ? t('Statistics reset') : t('GC executed'))
      void fetchStats()
    } catch {
      if (isCurrent()) toast.error(failureMessage)
    } finally {
      maintenanceFlight.current = false
      if (isCurrent()) setMaintenancePending(false)
    }
  }

  const diskEnabled = form.watch('performance_setting.disk_cache_enabled')
  const monitorEnabled = form.watch('performance_setting.monitor_enabled')
  const maxCacheSizeRaw = form.watch(
    'performance_setting.disk_cache_max_size_mb'
  )
  const maxCacheSizeMb =
    typeof maxCacheSizeRaw === 'number'
      ? maxCacheSizeRaw
      : Number(maxCacheSizeRaw) || 0

  const lowDiskSpace =
    diskEnabled &&
    stats?.disk_space_info &&
    stats.disk_space_info.free > 0 &&
    maxCacheSizeMb > 0 &&
    stats.disk_space_info.free < maxCacheSizeMb * 1024 * 1024

  const diskCachePercent =
    stats?.cache_stats?.disk_cache_max_bytes &&
    stats.cache_stats.disk_cache_max_bytes > 0
      ? Math.round(
          (stats.cache_stats.current_disk_usage_bytes /
            stats.cache_stats.disk_cache_max_bytes) *
            100
        )
      : 0

  function saveActions(section: SettingsTab) {
    const saving = savingTab === section
    const saveLabel = section === 'cache' ? t('Save cache settings') : t('Save overload protection')
    const dirty = tabFields[section].some((key) => form.getFieldState(key).isDirty)
    return (
      <div className='space-y-3 border-t pt-4'>
        {unverified[section] ? (
          <Alert variant='destructive'>
            <AlertDescription>{t('The last setting could not be verified. Read the saved value before trying again.')}</AlertDescription>
            <Button type='button' variant='outline' className='mt-2 min-h-11' disabled={savingTab !== null} onClick={() => { void reread(section) }}>
              {saving ? t('Loading...') : t('Read saved setting')}
            </Button>
          </Alert>
        ) : saveFailures[section] && (
          <Alert variant='destructive'>
            <AlertDescription>{t('The save was interrupted. Check the remaining changes before saving again.')}</AlertDescription>
          </Alert>
        )}
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <p role='status' className='text-muted-foreground text-sm'>
            {dirty ? t('Unsaved changes') : ''}
          </p>
          <Button type='submit' className='min-h-11' disabled={savingTab !== null || Boolean(unverified[section])}>
            {saving ? t('Saving...') : saveLabel}
          </Button>
        </div>
      </div>
    )
  }

  const { isDirty } = form.formState
  return (
    <SettingsSection title={t('Performance Settings')}>
      <FormNavigationGuard when={isDirty || savingTab !== null} />
      <Form {...form}>
        <Tabs value={tab} onValueChange={setTab} className='min-w-0 gap-4'>
          <TabsList variant='line' className='min-h-11 max-w-full justify-start'>
            {canMonitor && <TabsTrigger value='live' className='min-h-11 whitespace-normal'>{t('Live monitoring')}</TabsTrigger>}
            <TabsTrigger value='overload' className='min-h-11 whitespace-normal'>{t('Overload protection')}</TabsTrigger>
            <TabsTrigger value='cache' className='min-h-11 whitespace-normal'>{t('Cache & maintenance')}</TabsTrigger>
          </TabsList>
          {canMonitor && (
            <TabsContent value='live' keepMounted className='min-w-0'>
              <LiveMonitor key={identity} active={tab === 'live'} container={stats?.config?.is_running_in_container} initialCPUOverloads={stats?.cpu_overloads} />
            </TabsContent>
          )}
          <TabsContent value='overload' keepMounted className='min-w-0'>
            <SettingsForm onSubmit={(event) => { event.preventDefault(); return onSubmit('overload') }}>
              {/* System Performance Monitor */}
              <div>
                <h4 className='font-medium'>
                  {t('Overload protection')}
                </h4>
                <p className='text-muted-foreground mt-1 text-xs'>
                  {t(
                    'When protection is on, MyAPI rejects new relay requests if usage exceeds a threshold. Set a threshold to 0 to skip that check.'
                  )}
                </p>
              </div>

              <div className='grid grid-cols-1 gap-4 sm:grid-cols-3'>
                <FormField
                  control={form.control}
                  name='performance_setting.monitor_enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem className='sm:col-span-3'>
                      <SettingsSwitchContent>
                        <FormLabel>{t('Enable overload protection')}</FormLabel>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='performance_setting.monitor_cpu_threshold'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('CPU Threshold (%)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          step={1}
                          {...safeNumberFieldProps(field)}
                          disabled={!monitorEnabled}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='performance_setting.monitor_memory_threshold'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Memory Threshold (%)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          max={100}
                          step={1}
                          {...safeNumberFieldProps(field)}
                          disabled={!monitorEnabled}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='performance_setting.monitor_disk_threshold'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Disk Threshold (%)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          max={100}
                          step={1}
                          {...safeNumberFieldProps(field)}
                          disabled={!monitorEnabled}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
              {saveActions('overload')}
            </SettingsForm>
          </TabsContent>
          <TabsContent value='cache' keepMounted className='min-w-0 space-y-5'>
            <SettingsForm onSubmit={(event) => { event.preventDefault(); return onSubmit('cache') }}>
              {/* Disk Cache Settings */}
              <div>
                <h4 className='font-medium'>{t('Disk Cache Settings')}</h4>
                <p className='text-muted-foreground mt-1 text-xs'>
                  {t(
                    'When enabled, large request bodies are temporarily stored on disk instead of memory, significantly reducing memory usage. SSD recommended.'
                  )}
                </p>
              </div>

              <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
                <FormField
                  control={form.control}
                  name='performance_setting.disk_cache_enabled'
                  render={({ field }) => (
                    <SettingsSwitchItem>
                      <SettingsSwitchContent>
                        <FormLabel>{t('Enable Disk Cache')}</FormLabel>
                      </SettingsSwitchContent>
                      <FormControl>
                        <Switch
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </SettingsSwitchItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='performance_setting.disk_cache_threshold_mb'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Disk Cache Threshold (MB)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={1}
                          step={1}
                          {...safeNumberFieldProps(field)}
                          disabled={!diskEnabled}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Use disk cache when request body exceeds this size')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name='performance_setting.disk_cache_max_size_mb'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Max Disk Cache Size (MB)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={100}
                          step={1}
                          {...safeNumberFieldProps(field)}
                          disabled={!diskEnabled}
                        />
                      </FormControl>
                      {stats?.disk_space_info &&
                        stats.disk_space_info.total > 0 && (
                          <FormDescription>
                            {t('Free: {{free}} / Total: {{total}}', {
                              free: formatBytes(stats.disk_space_info.free),
                              total: formatBytes(stats.disk_space_info.total),
                            })}
                          </FormDescription>
                        )}
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>

              {lowDiskSpace && (
                <Alert variant='destructive'>
                  <AlertDescription>
                    {`${t('Warning')}: ${t('Available disk space')} (${formatBytes(stats?.disk_space_info?.free ?? 0)}) ${t('is less than the configured maximum cache size')} (${maxCacheSizeMb} MB). ${t('This may cause cache failures.')}`}
                  </AlertDescription>
                </Alert>
              )}

              {!stats?.config?.is_running_in_container && (
                <FormField
                  control={form.control}
                  name='performance_setting.disk_cache_path'
                  render={({ field }) => (
                    <FormItem className='max-w-md'>
                      <FormLabel>{t('Cache Directory')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder={t(
                            'Leave empty to use system temp directory'
                          )}
                          value={field.value ?? ''}
                          onChange={(event) => field.onChange(event.target.value)}
                          name={field.name}
                          onBlur={field.onBlur}
                          ref={field.ref}
                          disabled={!diskEnabled}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
              {saveActions('cache')}
            </SettingsForm>
            <Separator />
          <div className='space-y-4'>
            <div className='flex flex-wrap items-center gap-2'>
              <h4 className='font-medium'>{t('Cache and runtime statistics')}</h4>
              <Button variant='outline' size='sm' onClick={fetchStats} disabled={statsLoading}>
                {t('Refresh Stats')}
              </Button>
            </div>
            <Collapsible className='space-y-3'>
              <CollapsibleTrigger render={<Button variant='outline' className='min-h-11' />}>
                {t('More maintenance actions')}
              </CollapsibleTrigger>
              <CollapsibleContent className='flex flex-wrap gap-2'>
                <AlertDialog
                  open={cleanupOpen}
                  onOpenChange={(open, details) => {
                    if (!open && cacheCleanupFlight.current) {
                      details.cancel()
                      return
                    }
                    if (open) setCacheCleanupError('')
                    setCleanupOpen(open)
                  }}
                >
                  <AlertDialogTrigger
                    render={<Button variant='outline' size='sm' disabled={cacheCleanupPending || maintenancePending} />}
                  >
                    {t('Clean up inactive cache')}
                  </AlertDialogTrigger>
                  <AlertDialogContent className='flex max-h-[calc(100dvh-2rem)] min-w-0 flex-col gap-0 overflow-hidden p-0 [&_[data-myapi-button]]:min-h-11 [&_[data-myapi-button]]:min-w-11'>
                    <AlertDialogHeader className='shrink-0 border-b px-4 py-4 sm:px-6'>
                      <AlertDialogTitle>{t('Confirm cleanup of inactive disk cache?')}</AlertDialogTitle>
                    </AlertDialogHeader>
                    <section role='region' tabIndex={0} aria-label={t('Confirmation details')} className='min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain px-4 py-4 [overflow-wrap:anywhere] sm:px-6'>
                      <AlertDialogDescription>
                        {t('This will delete temporary cache files that have not been used for more than 10 minutes')}
                      </AlertDialogDescription>
                      {cacheCleanupError && <p role='alert' className='text-destructive mt-3 text-sm'>{cacheCleanupError}</p>}
                    </section>
                    <AlertDialogFooter className='m-0 shrink-0 border-t px-4 py-4 sm:px-6'>
                      <AlertDialogCancel disabled={cacheCleanupPending}>{t('Cancel')}</AlertDialogCancel>
                      <AlertDialogAction variant='destructive' onClick={clearDiskCache} disabled={cacheCleanupPending}>
                        {t('Confirm')}
                      </AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
                <Button variant='outline' size='sm' disabled={cacheCleanupPending || maintenancePending} onClick={() => { void runMaintenance('reset_stats') }}>
                  {t('Reset Stats')}
                </Button>
                <Button variant='outline' size='sm' disabled={cacheCleanupPending || maintenancePending} onClick={() => { void runMaintenance('gc') }}>
                  {t('Run GC')}
                </Button>
              </CollapsibleContent>
            </Collapsible>

            {statsLoading && <p role='status' className='text-muted-foreground text-sm'>{t('Loading...')}</p>}
            {statsError && <Alert variant='destructive'><AlertDescription>{statsError}</AlertDescription><Button className='mt-3 min-h-11 w-fit' variant='outline' disabled={statsLoading} onClick={() => { void fetchStats() }}>{t('Retry')}</Button></Alert>}
            {!statsLoading && !statsError && stats && (
              <>
                <div className='grid grid-cols-1 gap-4 md:grid-cols-2'>
                  {stats.cache_stats ? <>
                  <div className='space-y-2 rounded-lg border p-4'>
                    <p className='text-sm font-medium'>
                      {t('Request Body Disk Cache')}
                    </p>
                    {Number.isFinite(stats.cache_stats.current_disk_usage_bytes) && Number.isFinite(stats.cache_stats.disk_cache_max_bytes) ? <Progress value={diskCachePercent} /> : <p className='text-muted-foreground text-xs'>{t('Not available')}</p>}
                    <div className='text-muted-foreground flex flex-wrap justify-between gap-x-3 gap-y-1 text-xs'>
                      <span>
                        {Number.isFinite(stats.cache_stats.current_disk_usage_bytes) ? formatBytes(stats.cache_stats.current_disk_usage_bytes) : t('Not available')}{' '}
                        /{' '}
                        {Number.isFinite(stats.cache_stats.disk_cache_max_bytes) ? formatBytes(stats.cache_stats.disk_cache_max_bytes) : t('Not available')}
                      </span>
                      <span>
                        {t('Active Files')}:{' '}
                        {Number.isFinite(stats.cache_stats.active_disk_files) ? stats.cache_stats.active_disk_files : t('Not available')}
                      </span>
                    </div>
                    <StatusBadge variant='neutral' copyable={false}>
                      {t('Disk Hits')}: {Number.isFinite(stats.cache_stats.disk_cache_hits) ? stats.cache_stats.disk_cache_hits : t('Not available')}
                    </StatusBadge>
                  </div>
                  <div className='space-y-2 rounded-lg border p-4'>
                    <p className='text-sm font-medium'>
                      {t('Request Body Memory Cache')}
                    </p>
                    <div className='text-muted-foreground flex flex-wrap justify-between gap-x-3 gap-y-1 text-xs'>
                      <span>
                        {t('Current Cache Size')}:{' '}
                        {Number.isFinite(stats.cache_stats.current_memory_usage_bytes) ? formatBytes(stats.cache_stats.current_memory_usage_bytes) : t('Not available')}
                      </span>
                      <span>
                        {t('Active Cache Count')}:{' '}
                        {Number.isFinite(stats.cache_stats.active_memory_buffers) ? stats.cache_stats.active_memory_buffers : t('Not available')}
                      </span>
                    </div>
                    <StatusBadge variant='neutral' copyable={false}>
                      {t('Memory Hits')}:{' '}
                      {Number.isFinite(stats.cache_stats.memory_cache_hits) ? stats.cache_stats.memory_cache_hits : t('Not available')}
                    </StatusBadge>
                  </div>
                  </> : <p role='status' className='text-muted-foreground rounded-lg border p-4 text-sm'>{t('Cache statistics unavailable')}</p>}
                </div>

                {stats.disk_space_info && stats.disk_space_info.total > 0 && (
                  <div className='rounded-lg border p-4'>
                    <p className='mb-2 text-sm font-medium'>
                      {t('Cache Directory Disk Space')}
                    </p>
                    {Number.isFinite(stats.disk_space_info.used_percent) ? <Progress value={Math.round(stats.disk_space_info.used_percent)} /> : <p className='text-muted-foreground text-xs'>{t('Not available')}</p>}
                    <div className='text-muted-foreground mt-2 flex flex-wrap justify-between gap-x-3 gap-y-1 text-xs'>
                      <span>
                        {t('Used')}: {Number.isFinite(stats.disk_space_info.used) ? formatBytes(stats.disk_space_info.used) : t('Not available')}
                      </span>
                      <span>
                        {t('Available')}: {Number.isFinite(stats.disk_space_info.free) ? formatBytes(stats.disk_space_info.free) : t('Not available')}
                      </span>
                      <span>
                        {t('Total')}: {Number.isFinite(stats.disk_space_info.total) ? formatBytes(stats.disk_space_info.total) : t('Not available')}
                      </span>
                    </div>
                  </div>
                )}

                {stats.memory_stats && (
                  <div className='rounded-lg border p-4'>
                    <p className='mb-2 text-sm font-medium'>
                      {t('System Memory Stats')}
                    </p>
                    <div className='grid grid-cols-2 gap-2 text-xs md:grid-cols-5'>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('Allocated Memory')}:
                        </span>{' '}
                        {Number.isFinite(stats.memory_stats.alloc) ? formatBytes(stats.memory_stats.alloc) : t('Not available')}
                      </div>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('Total Allocated')}:
                        </span>{' '}
                        {Number.isFinite(stats.memory_stats.total_alloc) ? formatBytes(stats.memory_stats.total_alloc) : t('Not available')}
                      </div>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('System Memory')}:
                        </span>{' '}
                        {Number.isFinite(stats.memory_stats.sys) ? formatBytes(stats.memory_stats.sys) : t('Not available')}
                      </div>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('GC Count')}:
                        </span>{' '}
                        {Number.isFinite(stats.memory_stats.num_gc) ? stats.memory_stats.num_gc : t('Not available')}
                      </div>
                      <div>
                        <span className='text-muted-foreground'>Goroutines:</span>{' '}
                        {Number.isFinite(stats.memory_stats.num_goroutine) ? stats.memory_stats.num_goroutine : t('Not available')}
                      </div>
                    </div>
                  </div>
                )}

                {stats.disk_cache_info && (
                  <div className='rounded-lg border p-4'>
                    <p className='mb-2 text-sm font-medium'>
                      {t('Cache Directory Info')}
                    </p>
                    <div className='grid grid-cols-1 gap-2 text-xs sm:grid-cols-3'>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('Cache Directory')}:
                        </span>{' '}
                        <span className='font-mono [overflow-wrap:anywhere]'>
                          {typeof stats.disk_cache_info.path === 'string' ? stats.disk_cache_info.path : t('Not available')}
                        </span>
                      </div>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('Directory File Count')}:
                        </span>{' '}
                        {Number.isFinite(stats.disk_cache_info.file_count) ? stats.disk_cache_info.file_count : t('Not available')}
                      </div>
                      <div>
                        <span className='text-muted-foreground'>
                          {t('Directory Total Size')}:
                        </span>{' '}
                        {Number.isFinite(stats.disk_cache_info.total_size) ? formatBytes(stats.disk_cache_info.total_size) : t('Not available')}
                      </div>
                    </div>
                  </div>
                )}
              </>
            )}
          </div>
          </TabsContent>
        </Tabs>
      </Form>
    </SettingsSection>
  )
}
