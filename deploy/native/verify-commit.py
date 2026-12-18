#!/usr/bin/python3
"""固定コミットをUnixソケット経由で隔離検証する。"""
import os
import pathlib
import re
import shutil
import socket
import subprocess
import sys
import tempfile

MAX_BUNDLE = 64 * 1024 * 1024
OBJECT_FORMATS = {40: 'sha1', 64: 'sha256'}
COMMIT_ID = rb'(?:[0-9a-f]{40}|[0-9a-f]{64})'
GIT_ENV = {
	'PATH': '/usr/bin:/bin',
	'LC_ALL': 'C',
	'GIT_CONFIG_GLOBAL': '/dev/null',
	'GIT_CONFIG_NOSYSTEM': '1',
	'GIT_TERMINAL_PROMPT': '0',
	'GIT_NO_REPLACE_OBJECTS': '1',
}


def git(directory, *args):
	return subprocess.check_output(
		['/usr/bin/git', '-c', 'core.hooksPath=/dev/null',
		 '-c', 'core.fsmonitor=false', *args],
		cwd=directory, env=GIT_ENV, timeout=60,
	)


def revision(value):
	if not re.fullmatch(COMMIT_ID, value.encode('utf-8')):
		raise ValueError('expected a commit SHA')
	return value


def client(address):
	wanted = revision(os.environ.get('AGENTKEEPER_VERIFY_COMMIT', ''))
	with tempfile.TemporaryDirectory() as tmp:
		bundle = pathlib.Path(tmp) / 'snapshot.bundle'
		git('.', 'bundle', 'create', str(bundle), 'HEAD')
		size = bundle.stat().st_size
		if not 0 < size <= MAX_BUNDLE:
			raise ValueError('verification bundle exceeds limit')
		with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as connection:
			connection.settimeout(530)
			connection.connect(address)
			with connection.makefile('wb') as stream, bundle.open('rb') as source:
				stream.write(f'{wanted} {size}\n'.encode('ascii'))
				shutil.copyfileobj(source, stream)
			connection.shutdown(socket.SHUT_WR)
			with connection.makefile('rb') as response:
				return response.read(4) == b'OK\n'


def server(check):
	if not pathlib.Path(check).is_absolute():
		raise ValueError('expected absolute trusted check path')
	source = sys.stdin.buffer
	header = source.readline(max(OBJECT_FORMATS) + 10)
	if not re.fullmatch(COMMIT_ID + rb' [1-9][0-9]{0,7}\n', header):
		raise ValueError('invalid verification header')
	sha, length = header.decode('ascii').split()
	remaining = int(length)
	if remaining > MAX_BUNDLE:
		raise ValueError('verification bundle exceeds limit')
	with tempfile.TemporaryDirectory() as tmp:
		root = pathlib.Path(tmp)
		bundle = root / 'snapshot.bundle'
		with bundle.open('wb') as dest:
			while remaining:
				chunk = source.read(min(remaining, 65536))
				if not chunk:
					raise ValueError('truncated verification bundle')
				dest.write(chunk)
				remaining -= len(chunk)
		if source.read(1):
			raise ValueError('unexpected trailing input')
		repo = root / 'checkout'
		repo.mkdir()
		git(repo, 'init', '--quiet', f'--object-format={OBJECT_FORMATS[len(sha)]}')
		git(repo, 'fetch', '--quiet', '--no-tags', '--', str(bundle),
		    'HEAD:refs/heads/verify')
		if git(repo, 'rev-parse', 'refs/heads/verify^{commit}').strip() != sha.encode('ascii'):
			raise ValueError('bundle HEAD differs from requested commit')
		git(repo, 'checkout', '--quiet', '--detach', sha)
		env = dict(GIT_ENV, HOME=str(root), AGENTKEEPER_VERIFY_COMMIT=sha)
		answer = subprocess.run([check], cwd=repo, env=env, timeout=450,
		                        stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
		                        stderr=subprocess.DEVNULL, check=False)
		if answer.returncode != 0:
			return False
		print('OK', flush=True)
		return True


if __name__ == '__main__':
	try:
		if len(sys.argv) == 1:
			ok = client('/run/agentkeeper-verify/control.sock')
		elif len(sys.argv) == 3 and sys.argv[1] == '--server':
			ok = server(sys.argv[2])
		elif len(sys.argv) == 3 and sys.argv[1] == '--socket':
			ok = client(sys.argv[2])
		else:
			raise ValueError('invalid verification arguments')
	except (OSError, ValueError, subprocess.SubprocessError) as error:
		print(f'verification failed ({type(error).__name__})', file=sys.stderr)
		ok = False
	sys.exit(0 if ok else 1)
