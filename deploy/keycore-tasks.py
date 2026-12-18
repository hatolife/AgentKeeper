#!/usr/bin/python3
"""固定コミットのKeyCoreチケットからAgentKeeper登録用JSONを生成する。"""
import argparse
import json
import pathlib
import re
import subprocess
import sys


def read_commit(repo, revision):
	def git(*args):
		return subprocess.check_output(
			['git', '--no-replace-objects', '-C', str(repo), *args],
			timeout=15,
		).decode('utf-8')

	if not re.fullmatch(r'[0-9a-f]{40}', revision):
		raise ValueError('expected a full commit SHA')
	if git('rev-parse', revision + '^{commit}').strip() != revision:
		raise ValueError('expected a commit object')
	milestones = json.loads(git('show', revision + ':issue/milestones.json'))['tickets']
	tickets = {}
	for entry in git('ls-tree', '-z', revision + ':issue').split('\0'):
		match = re.fullmatch(r'100644 blob ([0-9a-f]{40})\t((\d{4})-[^/]+\.md)', entry)
		if not match:
			continue
		blob, filename, number = match.groups()
		body = git('cat-file', 'blob', blob)
		title, _, metadata = body.partition('\n')
		header = re.split(r'\n(?:## |[-*] |目的:)', '\n' + metadata, maxsplit=1)[0]
		status = re.findall(r'^状態:\s*(未着手|作業中|完了)\s*$', header, re.M)
		parent = re.findall(r'^親:\s*\[(\d{4})', header, re.M)
		if number in tickets or not title.startswith(f'# {number} ') or len(status) != 1 or len(parent) > 1:
			raise ValueError(f'invalid ticket {filename}')
		tickets[number] = (title[7:], status[0], parent[0] if parent else None, filename)
	if set(tickets) != set(milestones):
		raise ValueError('ticket and milestone sets differ')
	return tickets, milestones


def proposals(tickets, milestones, plan, state):
	def eligible(number):
		if number == '0064' or not set(milestones[number]).intersection('ABCDEFG'):
			return False
		parent, visited = tickets[number][2], {number}
		while parent:
			if parent in visited:
				raise ValueError(f'cyclic ticket ancestry: {number}')
			if parent == '0064':
				return False
			visited.add(parent)
			parent = tickets[parent][2]
		return True

	def verified(number):
		task = state.get('keycore-' + number, {})
		return task.get('status') == 'completed' and bool(re.fullmatch(r'[0-9a-f]{40}', task.get('verified_commit', '')))

	result = {'ready': [], 'waiting': [], 'tracked': []}
	for row in plan:
		number = row['ticket']
		title, status, _, filename = tickets[number]
		if not eligible(number):
			raise ValueError(f'ticket is outside initial scope: {number}')
		task_id = 'keycore-' + number
		if status == '完了' or task_id in state:
			result['tracked'].append({'id': task_id, 'ticket_status': status,
			                          'task_status': state.get(task_id, {}).get('status')})
			continue
		requirements = row.get('depends', [])
		priority = row['priority']
		if type(priority) is not int or not 0 <= priority <= 100:
			raise ValueError(f'invalid priority: {number}')
		if number in requirements or len(requirements) != len(set(requirements)):
			raise ValueError(f'invalid dependencies: {number}')
		dependencies = [dep for dep in requirements if tickets[dep][1] != '完了']
		blocked = [dep for dep in dependencies if not verified(dep)]
		if blocked:
			result['waiting'].append({'id': task_id, 'waiting_for': blocked})
			continue
		result['ready'].append({
			'id': task_id, 'title': title, 'priority': priority,
			'dependencies': ['keycore-' + dep for dep in dependencies],
			'objective': f'issue/{filename} の現行状態を照合する。作業範囲: ' + row['objective'],
			'acceptance': row['acceptance'] + f'。issue/{filename} に実測の進捗を記録し、一覧を再生成して整合性を確認する。',
		})
	result['ready'].sort(key=lambda task: (-task['priority'], task['id']))
	return result


if __name__ == '__main__':
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument('repo', type=pathlib.Path)
	parser.add_argument('revision')
	parser.add_argument('plan', type=pathlib.Path, help='管理者が管理する作業範囲・優先順位・依存関係のJSON')
	parser.add_argument('--state', type=pathlib.Path, help='AgentKeeperの状態スナップショット')
	args = parser.parse_args()
	try:
		plan = json.loads(args.plan.read_text())
		numbers = [row['ticket'] for row in plan]
		if len(numbers) != len(set(numbers)):
			raise ValueError('duplicate ticket in plan')
		state = {} if args.state is None else (
			json.load(sys.stdin)['tasks'] if args.state == pathlib.Path('-')
			else json.loads(args.state.read_text())['tasks']
		)
		output = proposals(*read_commit(args.repo, args.revision), plan, state)
		print(json.dumps(output, ensure_ascii=False, indent=2))
	except (KeyError, OSError, TypeError, ValueError, subprocess.SubprocessError) as error:
		print(f'KeyCore ticket plan failed: {error}', file=sys.stderr)
		sys.exit(1)
