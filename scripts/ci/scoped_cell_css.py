#!/usr/bin/env python3
"""scoped_cell_css.py —— 找出「写在 <style scoped> 里、却永远匹配不到」的类名。

背景（2026-11-29 实测）：ElTable 的 formatter / render 返回的 vnode 由 ElTable 自己的
render 上下文创建，父组件的 data-v-xxx 不会挂到这些元素上。于是同一份 SFC 里
<style scoped> 中为这些类名写的规则全部静默失效 —— 节点表格的任务名没有省略号、
副标题字号不对、警告色不出现，肉眼能看出「样式没生效」，但没有任何工具会报错。

判定（保守，宁可漏报也不误报）：
  1) 类名以字面量形式出现在 script 区（h(...) 的 class: 'x' / class: ['x', cond ? 'y' : '']）；
  2) 同一文件里该类的 CSS 规则只出现在带 scoped 的 <style> 块；
  3) 该文件完全不把这个类名用在 <template> 标记里（用了就说明元素由本组件渲染，能拿到 scope 标记）；
  4) 该文件 script 区出现 formatter:（说明确实在写表格单元格）。
命中即报。排除文件用与脚本同目录的 scoped_cell_css_excuses.json：
  {"files": {"src/views/X.vue": "为什么这里不是问题"}}
"""
import json, os, re, sys

ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'frontend', 'src'))
EXCUSES = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'scoped_cell_css_excuses.json')

BLOCK_RE = re.compile(r'<style([^>]*)>(.*?)</style>', re.S)
SCRIPT_RE = re.compile(r'<script[^>]*>(.*?)</script>', re.S)
TEMPLATE_RE = re.compile(r'<template>(.*?)</template>', re.S)
RULE_RE = re.compile(r'([^{}]+)\{[^{}]*\}', re.S)
CLASS_LITERAL = re.compile(r'''class\s*:\s*(\[[^\]]*\]|'[^']*'|"[^"]*")''')
QUOTED = re.compile(r"'([^']*)'|\"([^\"]*)\"")
TEMPLATE_CLASS_ATTR = re.compile(r'''(?::?class)\s*=\s*("([^"]*)"|'([^']*)')''')


def read(p):
    with open(p, encoding='utf-8') as f:
        return f.read()


def split_sections(src):
    """返回 (template 文本, script 文本, [(是否 scoped, css 文本)])"""
    styles = []
    for attrs, body in BLOCK_RE.findall(src):
        styles.append((('scoped' in attrs) or ('module' in attrs), body))
    rest = BLOCK_RE.sub('', src)
    tm = TEMPLATE_RE.search(rest)
    template = tm.group(1) if tm else ''
    script = '\n'.join(SCRIPT_RE.findall(rest))
    return template, script, styles


def class_names_in(expr):
    out = []
    for a, b in QUOTED.findall(expr):
        for token in (a or b).split():
            if token:
                out.append(token)
    return out


def scoped_classes(css):
    """块里出现的类名集合"""
    names = set()
    for m in RULE_RE.finditer(css):
        selector = m.group(1)
        for cls in re.findall(r'\.([A-Za-z_][\w-]*)', selector):
            names.add(cls)
    return names


def template_class_names(template):
    names = set()
    for m in TEMPLATE_CLASS_ATTR.finditer(template):
        raw = m.group(2) if m.group(2) is not None else (m.group(3) or '')
        for token in re.split(r'[\s]+', re.sub(r'\{\{.*?\}\}', ' ', raw)):
            token = token.strip('\'",.;()')
            if token and re.fullmatch(r'[A-Za-z_][\w-]*', token):
                names.add(token)
    for a, b in QUOTED.findall(template):
        for token in (a or b).split():
            if re.fullmatch(r'[A-Za-z_][\w-]*', token):
                names.add(token)
    return names


def main():
    excuses = {'files': {}}
    if os.path.exists(EXCUSES):
        with open(EXCUSES, encoding='utf-8') as f:
            excuses = json.load(f)

    findings = []
    scanned = 0
    for dirpath, _, files in os.walk(ROOT):
        if 'node_modules' in dirpath:
            continue
        for name in files:
            if not name.endswith('.vue'):
                continue
            path = os.path.join(dirpath, name)
            rel = os.path.relpath(path, ROOT)
            src = read(path)
            template, script, styles = split_sections(src)
            if 'formatter:' not in script:
                continue
            scanned += 1
            scoped = set()
            unscoped = set()
            for is_scoped, css in styles:
                (scoped if is_scoped else unscoped).update(scoped_classes(css))
            used_in_template = template_class_names(template)

            render_classes = []
            for m in CLASS_LITERAL.finditer(script):
                render_classes.extend(class_names_in(m.group(1)))

            dead = []
            for cls in sorted(set(render_classes)):
                if cls not in scoped:
                    continue
                if cls in unscoped:
                    continue
                if cls in used_in_template:
                    continue
                dead.append(cls)
            if dead:
                findings.append((rel, dead))

    excused = excuses.get('files', {})
    real = [(rel, dead) for rel, dead in findings if rel not in excused]

    print('扫描 %d 个含 formatter 的 .vue，命中 %d 个文件' % (scanned, len(findings)))
    for rel, dead in findings:
        tag = 'EXCUSED' if rel in excused else 'DEAD'
        print('  %-7s %s: %s' % (tag, rel, ', '.join(dead)))
        if rel in excused:
            print('           原因: ' + str(excused[rel]))
    print('SCOPED_CELL_CSS=' + ('FAIL' if real else 'PASS'))
    return 1 if real else 0


if __name__ == '__main__':
    sys.exit(main())
