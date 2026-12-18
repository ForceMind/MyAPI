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
import { AccessPolicyDialog } from '@/features/access-policy/components/access-policy-dialog'
import { useStatus } from '@/hooks/use-status'

import type { ApiKey } from '../types'
import { keyClientAddresses } from '../lib/client-configuration'

import { ApiKeysDeleteDialog } from './api-keys-delete-dialog'
import { ApiKeysMutateDrawer } from './api-keys-mutate-drawer'
import { useApiKeys } from './api-keys-provider'
import { CCSwitchDialog } from './dialogs/cc-switch-dialog'
import { ModelScopeDialog } from './model-scope-dialog'
import { SubscriptionShareDialog } from './subscription-share-dialog'
import { TokenBudgetDialog } from './token-budget-dialog'

function KeyClientImportDialog(props: { apiKey: ApiKey; tokenKey: string; onOpenChange: (open: boolean) => void }) {
  const { status } = useStatus()
  return <CCSwitchDialog open apiKey={props.apiKey} tokenKey={props.tokenKey} onOpenChange={props.onOpenChange} address={keyClientAddresses(status?.server_address, window.location.origin)} />
}

export function ApiKeysDialogs(props: {
  onReviewSavedKeys?: (name: string) => Promise<void>
}) {
  const { open, setOpen, currentRow, setCurrentRow, resolvedKey, setResolvedKey } = useApiKeys()
  const modelScopeFromUpdate = open === 'model-scope-from-update'

  return (
    <>
      {open === 'access-policy' && currentRow && (
        <AccessPolicyDialog
          tokenId={currentRow.id}
          onClose={() => setOpen(null)}
        />
      )}
      {open === 'budget' && currentRow && (
        <TokenBudgetDialog
          quotaEditor={
            <ApiKeysMutateDrawer
              open
              embeddedQuota
              currentRow={currentRow}
              onOpenChange={() => setOpen(null)}
            />
          }
          tokenId={currentRow.id}
          onClose={() => setOpen(null)}
        />
      )}
      {open === 'subscription-share' && currentRow && (
        <SubscriptionShareDialog
          tokenId={currentRow.id}
          onClose={() => setOpen(null)}
        />
      )}
      {(open === 'model-scope' || modelScopeFromUpdate) && currentRow && (
        <ModelScopeDialog
          apiKey={currentRow}
          onClose={() => setOpen(modelScopeFromUpdate ? 'update' : null)}
        />
      )}
      <ApiKeysMutateDrawer
        onManageQuota={() => setOpen('budget')}
        open={open === 'create' || open === 'update'}
        onOpenChange={(isOpen) => !isOpen && setOpen(null)}
        currentRow={open === 'update' ? currentRow || undefined : undefined}
        onEditModelScope={(key) => {
          setCurrentRow(key)
          setOpen('model-scope-from-update')
        }}
        onReviewSavedKeys={props.onReviewSavedKeys}
      />
      <ApiKeysDeleteDialog />
      {open === 'cc-switch' && currentRow && <KeyClientImportDialog
        key={currentRow.id}
        onOpenChange={(isOpen) => {
          if (!isOpen) {
            setResolvedKey('')
            setOpen(null)
          }
        }}
        tokenKey={resolvedKey}
        apiKey={currentRow}
      />}
    </>
  )
}
