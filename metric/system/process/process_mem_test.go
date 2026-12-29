// Licensed to Elasticsearch B.V. under one or more contributor
// license agreements. See the NOTICE file distributed with
// this work for additional information regarding copyright
// ownership. Elasticsearch B.V. licenses this file to you under
// the Apache License, Version 2.0 (the "License"); you may
// not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

//go:build freebsd || linux
// +build freebsd linux

package process

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elastic/elastic-agent-system-metrics/metric/system/resolve"
)

// statm reports size, rss and share in pages, and the page size is a kernel
// property: 4096 on most architectures, 16384 or 65536 on some arm64 and
// loong64 kernels, 65536 on ppc64le.
func TestReadMemDataUsesGivenPageSize(t *testing.T) {
	const pid = 123
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "proc", strconv.Itoa(pid)), 0o755))
	// size = 100 pages, rss = 50 pages, shared = 10 pages.
	statm := filepath.Join(root, "proc", strconv.Itoa(pid), "statm")
	require.NoError(t, os.WriteFile(statm, []byte("100 50 10 0 0 40 0\n"), 0o644))

	for _, pageSize := range []uint64{4096, 16384, 65536} {
		mem, err := readMemData(resolve.NewTestResolver(root), pid, pageSize)
		require.NoError(t, err)
		assert.Equal(t, 100*pageSize, mem.Size.ValueOr(0), "size with %d byte pages", pageSize)
		assert.Equal(t, 50*pageSize, mem.Rss.Bytes.ValueOr(0), "rss with %d byte pages", pageSize)
		assert.Equal(t, 10*pageSize, mem.Share.ValueOr(0), "share with %d byte pages", pageSize)
	}
}

// VmRSS in /proc/[pid]/status is reported by the kernel in kB, whatever the
// page size is. The collected RSS in bytes has to match it; with a hard-coded
// 4096 it was 16 times too small on 64 KB page kernels.
func TestGetMemDataMatchesProcStatus(t *testing.T) {
	const tolerance = 2 * 1024 * 1024

	for attempt := 0; attempt < 3; attempt++ {
		mem, err := getMemData(resolve.NewTestResolver("/"), os.Getpid())
		require.NoError(t, err)
		status, err := os.ReadFile("/proc/self/status")
		if err != nil {
			t.Skipf("no procfs status to compare with: %v", err)
		}

		got := mem.Rss.Bytes.ValueOr(0)
		want := procStatusBytes(t, status, "VmRSS")
		if got >= want-tolerance && got <= want+tolerance {
			return
		}
		// Both values are read from the live test process, so retry once it has settled.
		t.Logf("attempt %d: rss %d bytes, VmRSS %d bytes", attempt, got, want)
	}
	t.Fail()
}

// procStatusBytes returns the value of a "Name:  n kB" line of a
// /proc/[pid]/status file, converted to bytes.
func procStatusBytes(t *testing.T, status []byte, name string) uint64 {
	for _, line := range strings.Split(string(status), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[2] == "kB" && strings.TrimSuffix(fields[0], ":") == name {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			require.NoError(t, err)
			return value * 1024
		}
	}
	require.FailNowf(t, "field not found in process status", "%q", name)
	return 0
}
