"""Install the reverse export overlay on the pinned migration-patched checkout."""
import argparse
from pathlib import Path
from shutil import copyfile

parser = argparse.ArgumentParser()
parser.add_argument("checkout", type=Path)
parser.add_argument("--fixture", action="store_true")
args = parser.parse_args()
internal = args.checkout / "backend/internal"
service = internal / "service"
here = Path(__file__).resolve().parent


def insert(path, anchor, code):
    source = path.read_text()
    if source.count(anchor) != 1 or code + anchor in source:
        raise ValueError(f"unexpected pinned source: {path.name}")
    path.write_text(source.replace(anchor, code + anchor))


def install(name):
    destination = service / (name + ".go")
    if destination.exists():
        raise FileExistsError(destination)
    copyfile(here / (name + ".go.txt"), destination)


install("sub2api_export")
insert(service / "admin_service.go", "\treturn &adminServiceImpl{", """
	if err := (&CodexMigrationStore{client: entClient, accounts: accountRepo}).startReverseExport(); err != nil {
		panic("private Codex reverse export failed to start")
	}
""")
if args.fixture:
    install("sub2api_probe")
    test = internal / "server/routes/codex_migration_test.go"
    insert(test, '\tstatus, _, err = do("POST", fmt.Sprintf("/accounts/%d/refresh", targetID)', """
	require.NotNil(t, exchange)
	require.NoError(t, repo.SetSchedulable(ctx, targetID, true))
	require.NoError(t, service.ProbeReverseDispatch(ctx, repo, targetID))
	require.NoError(t, os.WriteFile(exchange.path+".first", signed, 0o600))
	require.NoError(t, os.Rename(exchange.path+".first", exchange.path))
	for deadline := time.Now().Add(80*time.Second); ; {
		if _, err := os.Stat(exchange.path+".used"); err == nil {
			break
		}
		select {
		case err := <-exchange.sourceResult:
			log, _ := os.ReadFile(exchange.sourceLog)
			t.Fatalf("MyAPI exited before rotation: %v %s", err, log)
		default:
		}
		require.True(t, time.Now().Before(deadline))
		time.Sleep(100*time.Millisecond)
	}
""")
    insert(test, '\tif output := os.Getenv("CODEX_MIGRATION_RECEIPT_FILE"); output != "" {',
           "\trequire.NoError(t, service.ProbeReverseDispatch(ctx, repo, targetID))\n")
