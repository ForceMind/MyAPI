# One-time Codex migration acceptance

The migration branch preserves Wei-Shaw/sub2api at `aa5d53fe81509314f371d53e3b3aa6495ac88b00`.
The patch contains the temporary feature and synthetic tests. The workflow checks out upstream independently.
This branch does not publish or deploy an image.

The temporary sub2api endpoint defaults to disabled. Enabling it requires an explicitly authorized JWT administrator ID and a private target-local directory for age identities.

- `SUB2API_CODEX_MIGRATION_OPERATOR_ID` is the sole administrator allowed to operate the feature.
- `SUB2API_CODEX_MIGRATION_KEY_DIR` must be an existing private directory (0700 is suitable).

The source review and both UI confirmations have been completed. The initial Actions run covers the target with local synthetic data.
The MyAPI source will be pinned separately when its authenticated HTTP fixture is ready. A test that uses only the MyAPI codec must not be reported as a full migration run.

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
