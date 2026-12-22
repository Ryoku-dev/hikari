package library

import "context"

type InstallInfo struct {
	Title           string          `json:"title,omitempty"`
	Version         string          `json:"version,omitempty"`
	DownloadSize    int64           `json:"download_size"`
	DiskSize        int64           `json:"disk_size"`
	DLCs            []DLC           `json:"dlcs,omitempty"`
	DownloadOptions []InstallOption `json:"download_options,omitempty"`
}

// InstallOption is one downloadable release offered by an external download
// source (HydraLinks' repacks). The title page shows the options of every
// source together, the way Hydra's repacks list does.
type InstallOption struct {
	SourceGameID string     `json:"source_game_id"`
	Title        string     `json:"title"`
	Name         string     `json:"name,omitempty"`
	Size         string     `json:"size,omitempty"`
	Source       string     `json:"source"`
	SourceURL    string     `json:"source_url"`
	UploadDate   string     `json:"upload_date,omitempty"`
	Option       int        `json:"option"`
	URIs         []string   `json:"uris,omitempty"`
	URIGroups    [][]string `json:"uri_groups,omitempty"`
}

type DLC struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	DownloadSize int64  `json:"download_size,omitempty"`
}

type InstallInfoProvider interface {
	InstallInfo(ctx context.Context, id, platform string) (InstallInfo, error)
}

type Updater interface {
	Update(ctx context.Context, id string, opts InstallOptions, progress func(InstallProgress)) error
}
