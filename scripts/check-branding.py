"""检查受版本管理的文件路径和文本，阻止旧产品标识重新进入当前项目。"""

import json
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
# 分段保存待检查字符串，避免检查器自身成为残留来源。
MARKERS = re.compile('|'.join(('np' + 's', 'np' + 'c', 'ne' + 'xio')), re.IGNORECASE)


def inspectable_text(path):
    """读取文本并排除不可修改的完整性摘要和第三方标准接口名。"""
    data = path.read_bytes()
    if b'\x00' in data:
        return ''
    try:
        content = data.decode('utf-8-sig')
    except UnicodeDecodeError:
        return ''
    if path.name == 'go.sum':
        # 模块路径仍参与检查，摘要中的随机字符不属于项目品牌。
        content = re.sub(r'h1:[A-Za-z0-9+/=]+', '', content)
    elif path.name == 'package-lock.json':
        # 只排除依赖完整性字段，依赖名称、地址及其他内容照常检查。
        content = re.sub(r'"integrity"\s*:\s*"[^\"]*"', '', content)
    elif path.name == 'jquery-3.4.1.min.js':
        # JSONP 回调是第三方库的标准接口，不能为消除子串而破坏接口。
        content = content.replace('jsonp' + 'Callback', '')
    return content


def main():
    """检查 Git 索引中的正式项目文件，供提交前和持续集成使用。"""
    # 其他任务的未提交设计草稿保留历史名称，纳入版本管理后才进入正式品牌检查。
    result = subprocess.run(
        ['git', 'ls-files', '--cached', '-z'],
        cwd=ROOT, check=True, stdout=subprocess.PIPE,
    )
    failures = []
    checked = 0
    for name in sorted(set(result.stdout.decode('utf-8').split('\0')) - {''}):
        path = ROOT / name
        if not path.is_file():
            continue
        checked += 1
        if MARKERS.search(name):
            failures.append({'文件': name, '问题': '文件路径包含旧标识'})
        for number, line in enumerate(inspectable_text(path).splitlines(), 1):
            if MARKERS.search(line):
                # 仅报告位置，不输出可能包含敏感内容的整行文本。
                failures.append({'文件': name, '行': number, '问题': '文本包含旧标识'})
    print(json.dumps({'检查文件数': checked, '残留': failures}, ensure_ascii=False, indent=2))
    return 1 if failures else 0


if __name__ == '__main__':
    sys.exit(main())
