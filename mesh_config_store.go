package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
)

const meshSizeLimit = 1024 * 1024

type meshRecord struct {
	Version int
	MeshConfig
	PrivateKey []byte
	RelayCodes []string
}

func meshDecode(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("内容格式错误")
	}
	return nil
}

func loadMesh(dir string) (MeshConfig, error) {
	var empty MeshConfig
	if dir == "" {
		return empty, errors.New("缺少设备配置目录")
	}
	path := filepath.Join(dir, meshFilename)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	if !info.Mode().IsRegular() || !meshPrivate(info) {
		return empty, errors.New("设备配置必须为当前用户的私有文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	cur, err := f.Stat()
	if err != nil || !os.SameFile(info, cur) {
		return empty, errors.New("配置文件已变更，请重试")
	}
	b, err := io.ReadAll(io.LimitReader(f, meshSizeLimit+1))
	if err != nil || len(b) > meshSizeLimit {
		return empty, errors.New("读取设备配置失败")
	}
	raw, err := openMeshData(dir, b)
	if err != nil {
		return empty, errors.New("无法解密设备配置，请确认当前用户")
	}
	defer clear(raw)
	var record meshRecord
	if meshDecode(raw, &record) != nil || record.Version != 1 || len(record.PrivateKey) != 32 {
		return empty, errors.New("设备配置损坏或版本不受支持")
	}
	c := record.MeshConfig
	c.Private = [32]byte(record.PrivateKey)
	clear(record.PrivateKey)
	c.Relays = record.RelayCodes
	if err := validateMesh(c); err != nil {
		return empty, err
	}
	return c, nil
}

func saveMesh(dir string, old, next MeshConfig) error {
	if dir == "" {
		return errors.New("缺少设备配置目录")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, meshFilename)
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = meshLock(lock); err != nil {
		return err
	}
	current, err := loadMesh(dir)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, old) {
		return errors.New("设备配置已变更，请刷新后重试")
	}
	if reflect.DeepEqual(current, next) {
		return nil
	}
	if !next.Address.IsValid() {
		return os.Remove(path)
	}
	raw, err := json.Marshal(meshRecord{1, next, next.Private[:], next.Relays})
	if err != nil {
		return err
	}
	defer clear(raw)
	b, err := protectMeshData(dir, raw)
	if err != nil {
		return errors.New("加密设备配置失败")
	}
	if len(b) > meshSizeLimit {
		return errors.New("设备配置过大")
	}
	tmp, err := os.CreateTemp(dir, ".x-net-mesh-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
