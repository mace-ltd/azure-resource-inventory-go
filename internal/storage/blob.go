package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"

	"github.com/mace-ltd/azure-resource-inventory-go/internal/azure"
	"github.com/mace-ltd/azure-resource-inventory-go/internal/config"
)

// UploadFiles uploads local report files to <yyyy>/<MM>/<dd>/<filename> using Entra ID OAuth.
func UploadFiles(ctx context.Context, cfg *config.Config, cred azcore.TokenCredential, filePaths []string) ([]string, error) {
	if cfg.StorageAccount == "" || len(filePaths) == 0 {
		return nil, nil
	}

	ep := azure.EndpointsFor(cfg.AzureEnvironment)
	serviceURL := fmt.Sprintf("https://%s.%s/", cfg.StorageAccount, ep.BlobSuffix)
	client, err := azblob.NewClient(serviceURL, cred, nil)
	if err != nil {
		return nil, fmt.Errorf("create azblob client for %q: %w", cfg.StorageAccount, err)
	}

	now := time.Now().UTC()
	var uploaded []string
	for _, p := range filePaths {
		f, err := os.Open(p)
		if err != nil {
			return uploaded, fmt.Errorf("open report %q: %w", p, err)
		}
		blobPath := fmt.Sprintf("%04d/%02d/%02d/%s", now.Year(), now.Month(), now.Day(), filepath.Base(p))
		_, uploadErr := client.UploadFile(ctx, cfg.StorageContainer, blobPath, f, nil)
		_ = f.Close()
		if uploadErr != nil {
			return uploaded, fmt.Errorf("upload %q to %s/%s: %w", p, cfg.StorageAccount, blobPath, uploadErr)
		}
		uploaded = append(uploaded, blobPath)
	}
	return uploaded, nil
}
