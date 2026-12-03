package autostart

import (
	"encoding/xml"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLaunchAgentArguments 用 XML 解析器回读路径和参数，验证中文及注入形状字符不会变成额外节点。
func TestLaunchAgentArguments(t *testing.T) {
	spec := Spec{ID: Identity("agent", t.TempDir()), Executable: "/应用目录/带 空格&符号/oryumo-agent", Arguments: []string{"-credentials", `/用户/"引号"<&路径>/identity.json`, "-ca", "/$变量/%证书.pem"}, Mode: "background"}
	decoder := xml.NewDecoder(strings.NewReader(string(launchAgent(spec, "/日志 & 空格"))))
	var arguments []string
	inArguments := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal("生成的 LaunchAgent XML 无效：", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "array" {
				inArguments = true
			}
			if inArguments && value.Name.Local == "string" {
				var text string
				if err := decoder.DecodeElement(&text, &value); err != nil {
					t.Fatal(err)
				}
				arguments = append(arguments, text)
			}
		case xml.EndElement:
			if value.Name.Local == "array" {
				inArguments = false
			}
		}
	}
	if !reflect.DeepEqual(arguments, append([]string{spec.Executable}, spec.Arguments...)) {
		t.Fatal("LaunchAgent 参数在 XML 编码后发生变化")
	}
}

// TestSystemdEscaping 验证关键展开字符被按 systemd 规则保护，而不是拼成 shell 命令执行。
func TestSystemdEscaping(t *testing.T) {
	value := systemdArgument(`/应用 目录/含"引号"/$变量/%n\证书`)
	expected := `"/应用 目录/含\"引号\"/$$变量/%%n\\证书"`
	if value != expected {
		t.Fatalf("systemd 特殊字符引用错误：%q", value)
	}
	unit := string(userService(Spec{Executable: "/opt/Oryumo Agent/oryumo-agent", Arguments: []string{"-credentials", "/tmp/身份.json"}}))
	if !strings.Contains(unit, `ExecStart="/opt/Oryumo Agent/oryumo-agent" "-credentials" "/tmp/身份.json"`) || strings.Contains(unit, "sh -c") {
		t.Fatal("单元未直接执行固定客户端")
	}
	if !strings.Contains(unit, "WantedBy=default.target") {
		t.Fatal("单元没有绑定当前用户会话目标")
	}
}

// TestProductIdentityAndValidation 验证不同身份互相隔离，越界标识和换行注入在写盘前被拒绝。
func TestProductIdentityAndValidation(t *testing.T) {
	directory := t.TempDir()
	id := Identity("agent", directory)
	if !validID.MatchString(id) || id == Identity("agent", directory+"-other") || id == Identity("connect", directory) {
		t.Fatal("产品或目录身份没有隔离")
	}
	spec := Spec{ID: id, Executable: filepath.Join(directory, "oryumo-agent"), Mode: "background"}
	if err := Validate(spec); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Spec){func(value *Spec) { value.ID = "../../other" }, func(value *Spec) { value.Arguments = []string{"abc\nExecStart=/other"} }, func(value *Spec) { value.Executable = "relative" }, func(value *Spec) { value.Mode = "unknown" }} {
		invalid := spec
		change(&invalid)
		if Validate(invalid) == nil {
			t.Fatal("接受了无效自启配置")
		}
	}
}
