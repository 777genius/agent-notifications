package main

import (
	"testing"

	"github.com/777genius/agent-notifications/internal/cursorinstall"
)

func TestCursorLinuxSourceQualificationKeepsKernelEvidenceSeparate(t *testing.T) {
	cases := []struct {
		kernel string
		want   string
	}{
		{"6.17.0-1022-azure", cursorP1Qualification},
		{"7.0.0-1017-azure", "cursor-linux-amd64-ubuntu24.04.5-kernel7.0.0-1017-azure-ext4:source-ci-pr497"},
		{"7.0.0-1014-aws", "cursor-linux-amd64-ubuntu24.04.5-kernel7.0.0-1014-aws-ext4:source-ci-aws-20261123"},
		{"7.0.0-1018-aws", ""},
		{"7.0.0-1018-aws-extra", ""},
		{"7.0.0-1018-aws\n", ""},
		{"7.0.0-1020-azure", "cursor-linux-amd64-ubuntu24.04.5-kernel7.0.0-1020-azure-ext4:source-ci-azure-20261203"},
		{"7.0.0-1019-azure", ""},
		{"7.0.0-1021-azure", ""},
		{"7.0.0-1020-aws", ""},
		{"7.0.0-1020-azure-extra", ""},
		{"7.0.0-1020-azure\n", ""},
		{"", ""},
		{"7.0.0-1013-aws", ""},
		{"7.0.0-1015-aws", ""},
		{"7.0.0-1014-azure", ""},
		{"7.0.0-1014-aws-extra", ""},
		{"7.0.0-1014-aws\n", ""},
		{"7.0.0-1017-generic", ""},
		{"7.0.0-1018-azure", ""},
	}
	for _, tc := range cases {
		t.Run(tc.kernel, func(t *testing.T) {
			got := cursorLinuxSourceQualification(tc.kernel)
			if got != tc.want {
				t.Fatalf("kernel %q evidence = %q, want %q", tc.kernel, got, tc.want)
			}
			if (got != "") != cursorinstall.SupportsLinuxSourceKernel(tc.kernel) {
				t.Fatal("source admission and evidence identity disagree")
			}
		})
	}
}

func TestCursorRecordedQualificationMatches(t *testing.T) {
	const other = "cursor-linux-amd64-ubuntu24.04.5-kernel7.0.0-1014-aws-ext4:source-ci-aws-20261123"
	for _, tc := range []struct {
		recorded, current string
		want              bool
	}{
		{"cursor-linux-amd64-ubuntu24.04.5-kernel7.0.0-1020-azure-ext4:qualification-candidate", cursorAzure1020Qualification, true},
		{cursorAzure1020Qualification, cursorAzure1020Qualification, true},
		{other, other, true},
		{cursorAzure1020Candidate, other, false},
		{other, cursorAzure1020Qualification, false},
		{cursorAzure1020Candidate + "-extra", cursorAzure1020Qualification, false},
		{cursorAzure1020Qualification, cursorAzure1020Candidate, false},
		{cursorAzure1020Candidate, "", false},
		{"", "", false},
		{"", cursorAzure1020Qualification, false},
	} {
		if got := cursorRecordedQualificationMatches(tc.recorded, tc.current); got != tc.want {
			t.Errorf("recorded %q, current %q: got %t, want %t", tc.recorded, tc.current, got, tc.want)
		}
	}
}
