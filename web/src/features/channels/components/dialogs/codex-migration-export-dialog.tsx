import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useEffect, useRef, useState, type ChangeEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { api } from '@/lib/api'
import { formatTimestampToDate } from '@/lib/format'

const endpoint = '/api/channel/codex-migration'
const channelIDs = [1, 2, 3]
const quiet = { skipBusinessError: true, skipErrorHandler: true }

type ReceiverFile = {
  request_id: string
  recipient_sha256: string
  expires_at: string
}

type Channel = {
  channel_id: number
  name: string
  reason?: string
}

type Preview = {
  request_id: string
  channels: Channel[]
  plan_sha256?: string
}

type Batch = {
  package_id: string
  state: 'draining' | 'awaiting_evidence' | 'ready_to_generate' | 'downloadable' | 'expired'
  expires_at: number
  ciphertext_sha256?: string
}

type Envelope<T> = {
  success: boolean
  data: T
}

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  actorID: number
}

export function CodexMigrationExportEntry({ actorID }: { actorID: number }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  return (
    <>
      <Button ref={trigger} variant='outline' onClick={() => setOpen(true)}>{t('Export migration package')}</Button>
      <CodexMigrationExportDialog open={open} onOpenChange={(next) => {
        setOpen(next)
        if (!next) window.requestAnimationFrame(() => trigger.current?.focus())
      }} actorID={actorID} />
    </>
  )
}

function receiverFromFile(raw: string): ReceiverFile | undefined {
  try {
    const parsed = JSON.parse(raw) as Partial<ReceiverFile> | null
    if (
      typeof parsed?.request_id === 'string' &&
      /^[a-f0-9-]{36}$/.test(parsed.request_id) &&
      typeof parsed.recipient_sha256 === 'string' &&
      /^[a-f0-9]{64}$/.test(parsed.recipient_sha256) &&
      typeof parsed.expires_at === 'string' &&
      Number.isFinite(Date.parse(parsed.expires_at))
    ) {
      return {
        request_id: parsed.request_id,
        recipient_sha256: parsed.recipient_sha256,
        expires_at: parsed.expires_at,
      }
    }
  } catch {
    return undefined
  }
  return undefined
}

export function CodexMigrationExportDialog({ open, onOpenChange, actorID }: Props) {
  const { t } = useTranslation()
  const verification = useSecureVerification()
  const queryClient = useQueryClient()
  const { copyToClipboard } = useCopyToClipboard()
  const storageKey = `myapi:codex-migration:${actorID}`
  const [file, setFile] = useState<{ raw: string; receiver: ReceiverFile }>()
  const [checked, setChecked] = useState(false)
  const [selected, setSelected] = useState<number[]>([])
  const [plan, setPlan] = useState<Preview>()
  const [requestID, setRequestID] = useState(() => sessionStorage.getItem(storageKey))
  const [fileError, setFileError] = useState<'invalid' | 'expired'>()
  const generatedFor = useRef<string | null>(null)
  const fileReadGeneration = useRef(0)
  const attemptedRequest = useRef<string | null>(null)

  const preview = useQuery({
    queryKey: ['codex-migration-preview', actorID, file?.raw],
    enabled: Boolean(open && file && checked && !requestID),
    queryFn: async ({ signal }) => {
      if (!file) throw new Error('missing receiver file')
      const { data } = await api.post<Envelope<Preview>>(
        `${endpoint}/preview`,
        { receiver_file: file.raw, recipient_sha256: file.receiver.recipient_sha256, channel_ids: channelIDs },
        { ...quiet, signal }
      )
      return data.data
    },
    retry: false,
  })

  const batch = useQuery({
    queryKey: ['codex-migration-batch', actorID, requestID],
    enabled: Boolean(open && requestID),
    queryFn: async ({ signal }) => {
      const { data } = await api.get<Envelope<Batch>>(`${endpoint}/exports`, {
        ...quiet,
        params: { request_id: requestID },
        signal,
      })
      return data.data
    },
    retry: false,
    refetchInterval: (query) =>
      query.state.data?.state === 'draining' || query.state.data?.state === 'ready_to_generate' ? 2000 : false,
  })

  const recheck = useMutation({
    mutationFn: async () => {
      if (!file) throw new Error('missing receiver file')
      const { data } = await api.post<Envelope<Preview>>(
        `${endpoint}/preview`,
        { receiver_file: file.raw, recipient_sha256: file.receiver.recipient_sha256, channel_ids: selected },
        quiet
      )
      if (!data.data.plan_sha256) throw new Error('no eligible scope')
      return data.data
    },
    onSuccess: setPlan,
  })

  const start = useMutation({
    mutationFn: async () => {
      if (!file || !plan?.plan_sha256) return
      const id = file.receiver.request_id
      await verification.startVerification(
        async (proof) => {
          if (!proof || attemptedRequest.current === id) return
          attemptedRequest.current = id
          // Save only the public request ID. If the response is lost, look up
          // the existing batch before offering a new confirmation.
          sessionStorage.setItem(storageKey, id)
          setRequestID(id)
          try {
            await api.post(
              `${endpoint}/exports`,
              {
                receiver_file: file.raw,
                recipient_sha256: file.receiver.recipient_sha256,
                channel_ids: selected,
                plan_sha256: plan.plan_sha256,
              },
              { ...quiet, headers: { 'X-Security-Proof': proof } }
            )
          } finally {
            void queryClient.invalidateQueries({ queryKey: ['codex-migration-batch', actorID, id] })
          }
        },
        {
          scope: `channel.codex.migration:${plan.plan_sha256}`,
          title: t('Verify to export Codex channels'),
          description: t('Confirm your identity before pausing and exporting the selected channels.'),
          preferredMethod: 'passkey',
        }
      )
    },
  })

  const generate = useMutation({
    mutationFn: async (packageID: string) => {
      await api.post(`${endpoint}/exports/${packageID}/generate`, {}, quiet)
    },
    onSettled: () => {
      void batch.refetch()
    },
  })

  const download = useMutation({
    mutationFn: async (packageID: string) => {
      const { data } = await api.get<Blob>(`${endpoint}/exports/${packageID}/download`, {
        ...quiet, responseType: 'blob',
      })
      const url = URL.createObjectURL(data)
      const link = document.createElement('a')
      link.href = url
      link.download = 'codex-migration.age'
      document.body.append(link)
      link.click()
      link.remove()
      window.setTimeout(() => URL.revokeObjectURL(url), 1000)
    },
  })

  const handleFile = async (event: ChangeEvent<HTMLInputElement>) => {
    const generation = ++fileReadGeneration.current
    const chosen = event.target.files?.[0]
    setFile(undefined)
    setFileError(undefined)
    setChecked(false)
    setSelected([])
    setPlan(undefined)
    if (!chosen) return
    if (chosen.size > 4096) {
      setFileError('invalid')
      return
    }
    try {
      const raw = await chosen.text()
      if (generation !== fileReadGeneration.current) return
      const receiver = receiverFromFile(raw)
      if (!receiver) {
        setFileError('invalid')
        return
      }
      if (Date.parse(receiver.expires_at) <= Date.now()) {
        setFileError('expired')
        return
      }
      setFile({ raw, receiver })
    } catch {
      if (generation === fileReadGeneration.current) setFileError('invalid')
    }
  }

  const state = batch.data?.state
  const packageID = batch.data?.package_id
  const generateFile = generate.mutate
  useEffect(() => {
    if (!open || state !== 'ready_to_generate' || !packageID || generatedFor.current === packageID) return
    generatedFor.current = packageID
    generateFile(packageID)
  }, [open, state, packageID, generateFile])
  const isNotFound = isAxiosError(batch.error) && batch.error.response?.status === 404
  const starting = start.isPending || verification.state.loading

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className='max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-xl'>
          <DialogHeader>
            <DialogTitle>{t('Export migration package')}</DialogTitle>
            <DialogDescription>{t('Move selected Codex channels to sub2api with one encrypted file.')}</DialogDescription>
          </DialogHeader>
          {requestID && (
            <section className='space-y-3' aria-live='polite'>
              {starting || batch.isPending ? <p>{t('Checking batch status')}</p> : null}
              {state === 'draining' && <p>{t('Waiting for active requests, refreshes, and accounting to finish.')}</p>}
              {state === 'awaiting_evidence' && (
                <Alert><AlertDescription>{t('An operation still needs verification. The selected channels remain paused.')}</AlertDescription></Alert>
              )}
              {state === 'expired' && (
                <Alert><AlertDescription>{t('The file expired. Check the target takeover status before resuming the source channels.')}</AlertDescription></Alert>
              )}
              {state === 'ready_to_generate' && (
                <Button disabled={generate.isPending} onClick={() => packageID && generateFile(packageID)}>
                  {generate.isPending ? t('Generating encrypted file') : t('Check or retry generation')}
                </Button>
              )}
              {state === 'downloadable' && batch.data && (
                <div className='space-y-3'>
                  <p className='font-semibold'>{t('File ready · awaiting takeover')}</p>
                  <p>{t('Expires at {{time}}', { time: formatTimestampToDate(batch.data.expires_at) })}</p>
                  <p className='break-all'>{batch.data.package_id}</p>
                  <div className='space-y-1'>
                    <p>{t('File checksum (SHA-256)')}</p>
                    <code className='block break-all'>{batch.data.ciphertext_sha256}</code>
                    <Button variant='outline' onClick={() => copyToClipboard(batch.data?.ciphertext_sha256 ?? '')}>{t('Copy checksum')}</Button>
                  </div>
                  <p>{t('Upload the encrypted file and enter its checksum in sub2api.')}</p>
                  <Button disabled={download.isPending} onClick={() => batch.data && download.mutate(batch.data.package_id)}>
                    {t('Download encrypted package')}
                  </Button>
                </div>
              )}
              {batch.isError && !starting && <Alert variant='destructive'><AlertDescription>{t('Could not confirm the batch. Check it before repeating the export.')}</AlertDescription></Alert>}
              {generate.isError || download.isError ? <Alert variant='destructive'><AlertDescription>{t('Could not prepare the file. Check the batch and try again.')}</AlertDescription></Alert> : null}
              <Button variant='outline' onClick={() => void batch.refetch()} disabled={batch.isFetching}>{t('Check batch status')}</Button>
              {isNotFound && !starting && (
                <Button variant='ghost' onClick={() => {
                  attemptedRequest.current = null
                  sessionStorage.removeItem(storageKey)
                  setRequestID(null)
                  setPlan(undefined)
                }}>{t('Return to file selection')}</Button>
              )}
            </section>
          )}
          {!requestID && plan && (
            <section className='space-y-3'>
              <h3 className='font-semibold'>{t('Pause and export selected channels')}</h3>
              <ul className='list-inside list-disc'>
                {plan.channels.map((channel) => <li key={channel.channel_id}>{channel.name || channel.channel_id}</li>)}
              </ul>
              <p>{t('The selected channels stop accepting requests and refreshing. The file is generated once active requests and accounting finish.')}</p>
              <p>{t('The channels remain paused while the target takeover is unconfirmed.')}</p>
            </section>
          )}
          {!requestID && !plan && (
            <section className='space-y-4'>
              <label className='block space-y-1'>
                <span>{t('Choose sub2api receiver file')}</span>
                <Input type='file' accept='.json,application/json' onChange={(event) => void handleFile(event)} />
              </label>
              {!file && !fileError && <p>{t('Download the receiver file from sub2api first.')}</p>}
              {fileError && <Alert variant='destructive'><AlertDescription>
                {fileError === 'expired' ? t('Receiver file expired') : t('Invalid receiver file')}
              </AlertDescription></Alert>}
              {file && (
                <>
                  <p>{t('Target fingerprint')}</p>
                  <code className='block break-all rounded-md border p-2'>{file.receiver.recipient_sha256}</code>
                  <label className='flex items-start gap-2'>
                    <input type='checkbox' checked={checked} onChange={(event) => {
                      setChecked(event.target.checked)
                      setSelected([])
                    }} />
                    {t('I checked the entire fingerprint in sub2api.')}
                  </label>
                </>
              )}
              {preview.isFetching && <p role='status'>{t('Checking selected channels')}</p>}
              {(checked && preview.isError) || recheck.isError ? <Alert variant='destructive'><AlertDescription>{t('Could not confirm the selected channels. Check the receiver file and selection.')}</AlertDescription></Alert> : null}
              {checked && preview.data && (
                <fieldset className='space-y-2'>
                  <legend className='font-semibold'>{t('Choose channels')}</legend>
                  {preview.data.channels.map((channel) => (
                    <label key={channel.channel_id} className='flex items-start gap-2'>
                      <input type='checkbox' disabled={Boolean(channel.reason)}
                        checked={selected.includes(channel.channel_id)}
                        onChange={(event) => setSelected((ids) => event.target.checked
                          ? [...ids, channel.channel_id]
                          : ids.filter((id) => id !== channel.channel_id))} />
                      <span>{channel.name || channel.channel_id}
                        {channel.reason && <span className='block text-muted-foreground'>{channelRejection(t, channel.reason)}</span>}
                      </span>
                    </label>
                  ))}
                </fieldset>
              )}
            </section>
          )}
          <DialogFooter>
            {plan && !requestID ? (
              <>
                <Button variant='outline' disabled={start.isPending} onClick={() => setPlan(undefined)}>{t('Review selection')}</Button>
                <Button disabled={start.isPending} onClick={() => start.mutate()}>{t('Confirm and generate')}</Button>
              </>
            ) : (
              <>
                <Button variant='outline' onClick={() => onOpenChange(false)}>{t('Close')}</Button>
                {!requestID && (
                  <Button disabled={!checked || !selected.length || recheck.isPending} onClick={() => recheck.mutate()}>
                    {t('Download encrypted package')}
                  </Button>
                )}
              </>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <SecureVerificationDialog
        open={verification.open}
        onOpenChange={(next) => { if (!next) verification.cancel() }}
        methods={verification.methods}
        state={verification.state}
        onVerify={async (method, code) => { await verification.executeVerification(method, code) }}
        onCancel={verification.cancel}
        onCodeChange={verification.setCode}
        onMethodChange={verification.switchMethod}
      />
    </>
  )
}

function channelRejection(t: ReturnType<typeof useTranslation>['t'], reason: string) {
  switch (reason) {
    case 'channel_disabled': return t('Channel is disabled')
    case 'multiple_credentials': return t('This channel has multiple credentials')
    case 'credentials_expired': return t('The credentials expired')
    case 'account_shared': return t('This account is used by another channel')
    case 'models_unavailable': return t('No valid model mapping')
    default: return t('Channel unavailable for migration')
  }
}
