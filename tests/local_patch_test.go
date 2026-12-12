package linktree

// Copied into internal/services/linktree by the build workflow.
// Fails the build if the single-file isolation patch stops working.
// Self-contained: it uses none of upstream's test helpers, so their changes
// cannot break it.

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/autobrr/qui/internal/fsops/local"
)

func TestLocalPatch_SingleFileIsolation(t *testing.T) {
	t.Parallel()

	const hash = "abcdef1234567890abcdef1234567890abcdef12"

	tests := []struct {
		name     string
		torrent  []string // file paths inside the torrent; the first is linked
		existing []string // paths already in the tracker folder; a trailing "/" makes a folder
		wantSave string   // save path relative to the tracker folder
		wantDir  string   // folder the add reserves, "" for none
	}{
		// The patch: a single file goes straight into the tracker folder.
		{name: "single file, name free", torrent: []string{"Movie.2024.mkv"}, wantSave: "."},
		{name: "single file, other files around", torrent: []string{"Movie.2024.mkv"}, existing: []string{"Other.mkv", "Other/"}, wantSave: "."},
		// Name taken: isolated like upstream, never overwritten.
		{name: "single file, name taken", torrent: []string{"Movie.2024.mkv"}, existing: []string{"Movie.2024.mkv"}, wantSave: "Movie.2024", wantDir: "Movie.2024"},
		{name: "single file, name and folder taken", torrent: []string{"Movie.2024.mkv"}, existing: []string{"Movie.2024.mkv", "Movie.2024/"}, wantSave: "Movie.2024--abcdef12"},
		// Unchanged upstream behavior.
		{name: "root folder torrent", torrent: []string{"Movie.2024/movie.mkv", "Movie.2024/subs.srt"}, wantSave: ".", wantDir: "Movie.2024"},
		{name: "rootless multi-file torrent", torrent: []string{"movie.mkv", "subs.srt"}, wantSave: "Movie.2024", wantDir: "Movie.2024"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			source := filepath.Join(root, "data", "source.mkv")
			require.NoError(t, os.MkdirAll(filepath.Dir(source), 0o755))
			require.NoError(t, os.WriteFile(source, []byte("movie"), 0o600))

			base := filepath.Join(root, "links")
			tracker := filepath.Join(base, "AvistaZ")
			require.NoError(t, os.MkdirAll(tracker, 0o755))
			for _, e := range tt.existing {
				p := filepath.Join(tracker, filepath.FromSlash(e))
				if e[len(e)-1] == '/' {
					require.NoError(t, os.MkdirAll(p, 0o755))
				} else {
					require.NoError(t, os.WriteFile(p, []byte("other"), 0o600))
				}
			}

			req := Request{
				Backend:       local.NewBackend(),
				Config:        Config{BaseDirs: []string{base}, Preset: PresetByTracker, Kind: Hardlink},
				TrackerFolder: "AvistaZ",
				Torrent:       Torrent{InfoHash: hash, Name: "Movie.2024", Files: tt.torrent},
				Links:         []Link{{TorrentPath: tt.torrent[0], SourcePath: source}},
			}
			plan, err := Plan(t.Context(), req)
			require.NoError(t, err)
			wantSave := filepath.Join(tracker, tt.wantSave)
			require.Equal(t, wantSave, plan.SavePath, "the plan shows where the add goes")

			tree, err := plan.Create(t.Context())
			require.NoError(t, err)
			require.Equal(t, wantSave, tree.SavePath)

			link := filepath.Join(wantSave, filepath.FromSlash(tt.torrent[0]))
			linkInfo, err := os.Stat(link)
			require.NoError(t, err)
			sourceInfo, err := os.Stat(source)
			require.NoError(t, err)
			require.True(t, os.SameFile(linkInfo, sourceInfo), "%s is not a link to the source", link)

			for _, e := range tt.existing {
				if e[len(e)-1] != '/' {
					content, err := os.ReadFile(filepath.Join(tracker, e))
					require.NoError(t, err)
					require.Equal(t, "other", string(content), "an existing file was overwritten")
				}
			}

			if tt.wantDir == "" {
				require.NotContains(t, tree.created.Dirs, tracker, "the tracker folder must never be reserved")
			} else {
				require.Contains(t, tree.created.Dirs, filepath.Join(tracker, tt.wantDir))
			}

			// Undoing the add removes its link and never the tracker folder.
			require.NoError(t, tree.Rollback(t.Context()))
			_, err = os.Lstat(link)
			require.ErrorIs(t, err, fs.ErrNotExist)
			require.DirExists(t, tracker)
		})
	}
}
