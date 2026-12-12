//go:build !windows

package main

import "errors"

func openLocalPath(_ string) error {
	return errors.New("当前平台不支持打开本地路径")
}
