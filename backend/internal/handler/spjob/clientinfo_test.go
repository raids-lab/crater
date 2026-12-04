package spjob

import (
	"testing"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
)

func TestClientInfoFromAnnotations(t *testing.T) {
	want := util.ClientInfo{Type: model.ClientTypeWeb, OS: "Android", Browser: "Chrome"}
	annotations := map[string]string{}
	vcjobservice.ApplyClientInfoAnnotations(annotations, want)

	got := clientInfoFromAnnotations(annotations)
	if got == nil || *got != want {
		t.Fatalf("clientInfoFromAnnotations = %+v, want %+v", got, want)
	}
	if got := clientInfoFromAnnotations(map[string]string{}); got != nil {
		t.Fatalf("empty annotations = %+v, want nil", got)
	}
}
