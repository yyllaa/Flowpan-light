package service

import (
	"errors"
	"testing"

	"flowpan/app/p115"
)

func TestMP115OpenFolderExistsError(t *testing.T) {
	if !isMP115OpenFolderExistsError(&p115.APIError{Code: 20004, Message: "目录名称已存在"}) {
		t.Fatal("expected OpenAPI folder exists code to be recognized")
	}
	if !isMP115OpenFolderExistsError(errors.New("code=20004: directory already exists")) {
		t.Fatal("expected textual folder exists error to be recognized")
	}
	if isMP115OpenFolderExistsError(&p115.APIError{Code: 20009, Message: "父目录不存在"}) {
		t.Fatal("parent missing should not be treated as folder exists")
	}
}
