# Meshara

Meshara is a self-hosted catalog for 3D-print projects. A project groups slicer files, printable parts, source CAD, images, documentation, and print notes. The app serves the compiled React frontend and keeps catalog state in PostgreSQL. Originals stay in filesystem libraries.

## Start a read-only catalog

Set `MESHARA_LIBRARY_ROOT` to the parent directory containing the folders you want to catalog on the Docker host. Compose mounts that root read-only at `/libraries`. The fallback is `./models`, and existing `MESHARA_MODELS_DIR` settings continue to work.

```powershell
$env:MESHARA_LIBRARY_ROOT = 'G:\path\to\models'
docker compose up --build -d --wait
```

Open [Meshara](http://127.0.0.1:8080), or use the port configured by `MESHARA_PORT`. Create the first administrator, then open **Libraries → Browse** and choose the mounted root or a subfolder. Click **Scan library**. Top-level folders within the selected library become projects, and loose files with the same basename are grouped together. Rescans preserve project and file IDs, metadata, and manual file moves. The app skips hidden files and symbolic links when scanning.

An unreadable subtree cancels reconciliation for that scan. An empty scan preserves existing inventory by default. To allow a genuinely empty library to mark all previously scanned files missing, create a hidden `.meshara-library` file at the root on the original storage.

Set `MESHARA_SCAN_INTERVAL=6h` to enable scheduled scans after setting up the libraries. Inspect [health](http://127.0.0.1:8080/healthz), the [library API](http://127.0.0.1:8080/api/libraries), and [API docs](http://127.0.0.1:8080/docs) when verifying a deployment.

## Preview and organize

SolidCraft (`.sc`) files with an embedded thumbnail show a static preview in the file list and can be selected as project covers.

Open a 3MF, STL, OBJ, or GLB from a project's file list. The viewer supports orbit, pan, zoom, and reset. The 3MF parser supports core geometry, nested components, saved build transforms, and plate metadata and object/part filament assignments in the Bambu/Orca-style project layout. Dense plates can show the slicer's saved image and offer a simplified 3D view. Unsupported slicer layouts fall back to combined geometry or an embedded cover where available. Painted surfaces can differ from the slicer. STL dimensions are displayed in assumed millimeters, and OBJ uses the units in which it was authored. GLB previews show static geometry and base colors from self-contained files.

Download an individual original or a project ZIP with its library-relative paths. The original download is served directly from disk. Edit file labels and move files to another catalog project within the same library or create a new project from a file. Search titles, tags, notes, and filenames. A query such as `13.2` also matches `13p2` in a filename. The catalog URL preserves filters and sorting. Projects can show text instructions inline and record print outcomes against specific file revisions.

Deleting an individual file or replacing a file with version tracking off moves its previous contents to the project's file trash. Administrators can restore or permanently delete the archived revision. If the original path is occupied, restoration creates a separate copy. Trash is stored in hidden directories in the library and tracked in PostgreSQL, so back up both to preserve recovery.

Open a file's **Version history** and turn on **Track versions** to keep previous replacements with the file. The active copy keeps its path and download URL. The history shows storage used by saved revisions and lets you preview supported formats, download the original bytes, restore, or prune a revision. Restoring makes the saved bytes active and keeps the outgoing copy in history. Tracking applies to replacements made through Meshara. If you delete a file, its saved revisions become individual entries in the project's file trash.

Project deletion is permanent and requires a writable library and the exact project name. It deletes the catalog entry, print history, and all files assigned to the project, including its file trash.

## Sign in and import

Create the first administrator locally before making the installation available remotely. Enter and confirm the administrator's password during setup. To require a setup key as well, set `MESHARA_SETUP_KEY` in `.env` and enter its value in the **Setup key** field. If you previously configured `MESHARA_PASSWORD`, rename it to `MESHARA_SETUP_KEY`. The old setting still works when the new one is unset. Once setup is complete, use your account credentials to sign in. Administrators can add and disable users from **Users**. Viewers can browse, preview, and download catalog files.

Compose publishes ports on localhost. For remote access, keep the application port and PostgreSQL private, and terminate HTTPS at a reverse proxy that preserves the request host and sets `X-Forwarded-Proto: https`.

To permit uploads, provision a dedicated writable directory for the app's container user, set `MESHARA_LIBRARY_ROOT` to that directory, and set `MESHARA_MODELS_MODE=rw`. Recreate the application container, then use **Enable uploads** on an existing library or add the directory as a writable library. To mount both Manyfold originals and writable storage, add separate bind mounts under `/libraries` and configure each subdirectory as its own library.

Choose **Import** in the top bar or on a writable library. Add files or ZIPs, enter project details, then review and confirm. Meshara opens the new project after indexing the upload. Paths inside ZIPs are preserved. Uploads and expanded files are capped at 512 MiB and 5,000 files. Abandoned reviews are hidden directories named `.meshara-import-*`; clear them during maintenance when no imports are in progress.

## Backup and restore

Back up the original directories and the PostgreSQL catalog. Keep the mounted paths stable when restoring so catalog IDs still resolve to the same originals. For a consistent snapshot, stop Meshara during the file backup and database dump to pause imports and catalog writes.

```sh
docker compose stop meshara
docker compose exec db pg_dump -U meshara -d meshara -Fc -f /tmp/meshara.dump
docker compose cp db:/tmp/meshara.dump ./meshara.dump
docker compose start meshara
```

Restore originals first. Restore the dump into an empty Meshara PostgreSQL database before starting Meshara. Back up deployment settings and the authentication password separately. Preview geometry derives from the originals on demand, and generated thumbnails are cached in memory by file revision.

## Develop and verify

Install Go 1.25 or later, Node 22, pnpm 11, Docker Compose, and sqlc. Start the database, point the server at a local fixture directory, and run Vite in a second terminal.

```powershell
docker compose up -d --wait db
$env:DATABASE_URL = 'postgres://meshara:meshara_dev@127.0.0.1:54329/meshara?sslmode=disable'
$env:MESHARA_LIBRARY_BASE = 'G:\path\to\models'
go run ./cmd/meshara
```

```powershell
pnpm --dir web install --frozen-lockfile
pnpm --dir web dev
```

Vite listens on [localhost:5173](http://localhost:5173) and proxies API requests to Go on port 8080. Run `sqlc generate` after editing catalog queries or migrations. Use these checks before release.

```powershell
go test ./...
go vet ./...
pnpm --dir web build
docker compose config --quiet
```

Set `MESHARA_TEST_DATABASE_URL` to a disposable PostgreSQL database to enable the scan, search, regrouping, and download integration test. Run Compose with a fresh project name and database, scan a mixed library, restart the stack, and verify the catalog persists.

The three-color kit archive contains separate Red, Blue, and Gray single-plate models. The multi-plate release check requires a single project saved from the slicer with multiple plates. Keep personal 3MFs outside the repository. Set `MESHARA_TEST_3MF_FILES` to a platform-delimited list of paths to exercise parsing and original download hashes. Compare the slicer's plate list, membership, placement, orientation, and saved colors against the browser before marking a slicer layout as validated.

## Container releases

Every PR merged into `main` publishes a Linux x86-64 image to `ghcr.io/deranjer/meshara` and creates a GitHub release. The first release is `v0.1.0`. Subsequent merges increment the patch version by default. Add `release:minor` or `release:major` to a PR before merging to choose a larger bump. If both labels are present, the major bump wins.

Use `ghcr.io/deranjer/meshara:latest` to follow releases or pin a version such as `ghcr.io/deranjer/meshara:0.1.0`. The [Publish Meshara image](https://github.com/deranjer/meshara/actions/workflows/publish-image.yml) workflow can also publish the current `main` commit manually. To allow anonymous pulls, set the package visibility to public after the first publish.
