/*******************************************************************************
* Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
*
* Permission is hereby granted, free of charge, to any person obtaining
* a copy of this software and associated documentation files (the
* "Software"), to deal in the Software without restriction, including
* without limitation the rights to use, copy, modify, merge, publish,
* distribute, sublicense, and/or sell copies of the Software, and to
* permit persons to whom the Software is furnished to do so, subject to
* the following conditions:
*
* The above copyright notice and this permission notice shall be
* included in all copies or substantial portions of the Software.
*
* THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
* EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
* MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
* NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
* LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
* OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
* WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*
* SPDX-License-Identifier: MIT
******************************************************************************/

package containerchecks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerfilesShipLicenseFiles(t *testing.T) {
	dockerfiles := findServiceDockerfiles(t)
	if len(dockerfiles) == 0 {
		t.Fatal("expected at least one service Dockerfile")
	}

	for _, dockerfilePath := range dockerfiles {
		serviceName := filepath.Base(filepath.Dir(dockerfilePath))
		t.Run(serviceName, func(t *testing.T) {
			assertDockerfileShipsLicenseFiles(t, dockerfilePath, serviceName)
		})
	}
}

func assertDockerfileShipsLicenseFiles(t *testing.T, dockerfilePath string, serviceName string) {
	t.Helper()

	content, err := os.ReadFile(filepath.Clean(dockerfilePath)) // #nosec G304 -- repository-local Dockerfile path discovered from cmd service directories.
	if err != nil {
		t.Fatalf("read %s: %v", dockerfilePath, err)
	}

	required := []string{
		"sh scripts/collect-licenses.sh /app/third-party-licenses ./cmd/" + serviceName + " ./internal/healthprobe",
		"COPY LICENSE NOTICE.md /licenses/",
		"COPY --from=builder /app/third-party-licenses /licenses/third-party",
	}
	for _, line := range required {
		if !strings.Contains(string(content), line) {
			t.Errorf("%s does not contain %q", dockerfilePath, line)
		}
	}
}
