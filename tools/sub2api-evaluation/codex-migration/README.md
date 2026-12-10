# One-time Codex migration acceptance

The migration branch preserves Wei-Shaw/sub2api at `aa5d53fe81509314f371d53e3b3aa6495ac88b00`.
The patch contains the temporary feature and synthetic tests. The workflow checks out upstream independently.
This branch does not publish or deploy an image.

The temporary sub2api endpoint defaults to disabled. Enabling it requires an explicitly authorized JWT administrator ID and a private target-local directory for age identities.

- `SUB2API_CODEX_MIGRATION_OPERATOR_ID` is the sole administrator allowed to operate the feature.
- `SUB2API_CODEX_MIGRATION_KEY_DIR` must be an existing private directory (0700 is suitable).

The source review and both UI confirmations have been completed. The initial Actions run covers the target with local synthetic data.
The workflow pins the MyAPI source independently. Codec-only, SQLite handoff, authenticated Root HTTP, and normal application-route results are recorded separately below.

Completion requires both fixed source SHAs, the applied patch identity, a passing frontend and PostgreSQL check, a real MyAPI export test, and an actual sub2api import and fake OAuth refresh of the same target account.

[Initial Actions run](https://github.com/ForceMind/MyAPI/actions/runs/48485733775): the target API passed with real PostgreSQL and fake OAuth. The UI job exposed incorrectly nested locale keys; this follow-up moves them into the existing account namespace and adds a lost-response interaction regression.

[Target acceptance](https://github.com/ForceMind/MyAPI/actions/runs/48486186641): the target UI regression and production build passed, as did PostgreSQL, offline preview, tamper rejection, concurrent retries and fake OAuth. The next run also injects a failure immediately before saving the PostgreSQL receipt to check that the newly created account rolls back.

The next acceptance uses the actual age codec at MyAPI `1a243bc44e1ab5fd70c34fbea00f9ea03bd2ff47`, called by the source-provided synthetic adapter. The adapter includes a nonempty model mapping for both fixture accounts to exercise the target's configured-model requirement. Source administration HTTP, SQLite drain and pause are outside this codec run.

[MyAPI codec exchange](https://github.com/ForceMind/MyAPI/actions/runs/48487624570) passed. The target imported the ciphertext from the pinned sender, verified the separate checksum, and refreshed the same test account through fake OAuth. The frontend component test and production build also passed.

[MyAPI SQLite handoff](https://github.com/ForceMind/MyAPI/actions/runs/48488005056) passed at evaluation commit `d81c8950c6b0460e885fe631d2d45c04ac2a2591`. MyAPI `9ab38cc142d7c0ae931b035336acc3b7d59aedb9` used file-backed SQLite to reserve and pause two channels, reject finalizing while relay work was in flight, drain it, and persist the encrypted package. The workflow added only two synthetic model mappings to the test file. The target opened the persisted package, took over one account, demonstrated PostgreSQL rollback on a receipt error, sealed the other channel without taking it over, and refreshed the first account through fake OAuth. The source Root HTTP and browser export remain to be verified.

[Target model and refresh-candidate regression](https://github.com/ForceMind/MyAPI/actions/runs/48488725008) passed. It confirms that the stored model mapping survives import and that the original sub2api refresh selector finds the newly taken-over OAuth account while it remains unschedulable.

The Root HTTP exchange pins MyAPI `71c5d8473f3020c3cf3882505b77a2f2976ec173`. The fixture mounts the real MyAPI handlers in test, uses the Root session, Origin and action-scoped security proof, downloads the persisted age file, and passes the API's independent checksum to the same sub2api PostgreSQL lifecycle. The workflow uses the pinned MyAPI tree without editing the fixture. MyAPI's normal router registration and browser entry remain separate acceptance items.

[Initial Root HTTP exchange](https://github.com/ForceMind/MyAPI/actions/runs/48491134400) passed the frontend job and stopped during MyAPI test setup. Its fixture created the same Root session twice and hit the SQLite unique constraint. MyAPI `6a7ae82ebae8d33d9cbbc62000db0c3e9b6e0123` reuses the real fixture session and derives the security-proof identity from that same token. All route and import assertions are retained for the rerun.

[Root HTTP rerun](https://github.com/ForceMind/MyAPI/actions/runs/48491793694) passed the frontend and progressed to MyAPI admission. The source passed a quota subject reference where the gate required a hexadecimal identity. MyAPI `2df8030d481880e7ece97f0ac17bf9d94a21bee8` derives the same admission digest from the verified account subject in the production eligibility check and the paired fixture.

[Root HTTP exchange and takeover](https://github.com/ForceMind/MyAPI/actions/runs/48492530323) passed with evaluation commit `1b9a2fba162b4468e20b11948cb164fa51db8063`, MyAPI `2df8030d481880e7ece97f0ac17bf9d94a21bee8`, and the unchanged sub2api upstream base above. Patch SHA-256 is `bfe3ede8a0e958af0fbfa95d8ff1279b7fc0ac40924f0afef34e4bf04ce009c4`. The Root route fixture exported via authenticated HTTP after source drain. The target accepted the API-published checksum and downloaded bytes, then proved PostgreSQL takeover, terminal sealing, replay recovery and same-account fake OAuth rotation. The sub2api frontend component regression and build passed. The source fixture still mounts its routes inside the test; the normal MyAPI application routes and page entry are tracked separately.

The target lifecycle now calls the registered `/api/v1/admin` endpoints through sub2api's authentication middleware. The isolated PostgreSQL fixture creates two administrator accounts, signs synthetic JWTs, and stores one synthetic legacy administrator key. The route checks anonymous access, an unrelated administrator and the legacy key before exercising the same takeover, receipt and native refresh scenarios.

[First registered-route run](https://github.com/ForceMind/MyAPI/actions/runs/48499240271) stopped during fixture setup because the test binary had not loaded the Ent schema runtime used by the server. The fixture now uses the same schema runtime initialization before inserting synthetic settings and administrators.

[Registered sub2api admin route acceptance](https://github.com/ForceMind/MyAPI/actions/runs/48499568591) passed at evaluation commit `f9789deda85a35cc2a8c12c9e02798809a3faa9c` with patch SHA-256 `b010193ec87f2d5ab82b9e41375fd9131ae3cc183734fe33a0d6fcff1d92f08b`. The test uses the normal sub2api admin registration, middleware, synthetic JWTs and PostgreSQL for the full import/refresh lifecycle. It also verifies rejection of anonymous requests, an unrelated administrator and an authenticated legacy administrator key. Both the backend lifecycle and the frontend build/component job passed. MyAPI still uses the previously pinned Root test fixture pending publication of its normal application routes.

The next paired run pins MyAPI `e79329708b0179c8d198ea9547959a32d773589b`. Its fixture uses the normal application routes and Root capability discovery. It exercises source relay routing, verifies that admission blocks a paused account before fake transport, exercises both OAuth refresh guards, and confirms the hold remains when the export UI is disabled. The paired test sends only synthetic data to the target's normal authenticated routes. [MyAPI CI](https://github.com/ForceMind/MyAPI/actions/runs/48503971557)

[First normal MyAPI route exchange](https://github.com/ForceMind/MyAPI/actions/runs/48504147057) passed the target frontend and stopped during MyAPI fixture compilation because relay error types were imported from the wrong package. The source frontend job also rejected a nested ternary in the new dialog. MyAPI `c55dd56c8a50729a1b4b58c510d09e033512d080` fixes both while retaining the new routing and refresh assertions. The next paired run uses that unmodified tree.

[Second normal MyAPI route exchange](https://github.com/ForceMind/MyAPI/actions/runs/48504699749) passed the target frontend and reached the source runtime assertions. Its synthetic accounts had no remaining quota and the unselected request lacked the local Key context required for ordinary admission. The next run pins MyAPI `857710a0d35942a63482915ef5f7ada03c5208b0`, which supplies both pieces of fixture data and retains the blocked-account and fake-transport assertions.

[Normal MyAPI export and sub2api takeover](https://github.com/ForceMind/MyAPI/actions/runs/48505535659) passed both jobs. The evaluation commit is `1809c6ac37f67f2519bdff8a0d11c440bcd628a1`, MyAPI is `857710a0d35942a63482915ef5f7ada03c5208b0`, and the sub2api baseline is `aa5d53fe81509314f371d53e3b3aa6495ac88b00`. Patch SHA-256 is `b010193ec87f2d5ab82b9e41375fd9131ae3cc183734fe33a0d6fcff1d92f08b`. The pinned source test registers the normal MyAPI router, uses the real Root and proof checks, verifies selection, relay and OAuth pause behavior against fake transport, and downloads the saved age package and API checksum. The target opens the same file through its registered admin routes, proves offline preview, tamper rejection, replay-safe PostgreSQL takeover, durable receipt and an independent fake OAuth refresh for the same target account. The sub2api frontend component regression and build passed. Browser operation, real OAuth and live migration were outside this acceptance run.

## Signed terminal receipts

The administrator can download a signed receipt from `GET /api/v1/admin/codex-migration/receipts/:package_id/signed`. The regular receipt route still serves the UI. Without a signer or a signed terminal channel, the new route returns an error. The synthetic fixture creates a temporary `receipt-signer.json` in the existing private key directory using mode 0600, with a test-only instance ID and a randomly generated Ed25519 private seed. The seed stays on the target. This run does not configure a real signer.

The target records account binding and terminal outcome in a single PostgreSQL transaction. A seal prevents later takeover of the same package and earlier recipient requests for the same source channel or account. Existing target accounts and prior takeovers conflict with sealing. The signed envelope omits pending and older rows without binding evidence. The first Actions run covers the real target routes, partial and complete signatures, rejected legacy API credentials, tampering, repeat-byte stability, and stale alternate requests. The next run will pass a signed receipt to the pinned MyAPI verifier and check source recovery against the original synthetic batch.

The signed-recovery run pins MyAPI `16bfa8ddbdce9f98031bf318208f9e5b54b45850`. The target passes only the synthetic instance ID and public key to the same MyAPI subprocess that exports the package. After target-side takeover and sealing, it writes the downloaded signed response to the shared fixture via atomic rename. MyAPI verifies it against the live synthetic batch and checks partial release, repeated receipt submission and replay after a new pause. [MyAPI CI](https://github.com/ForceMind/MyAPI/actions/runs/48515604042)
