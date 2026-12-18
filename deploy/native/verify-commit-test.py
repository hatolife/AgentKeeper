#!/usr/bin/python3
"""隔離検証のソケット入力形式を両方のGitオブジェクト形式で試す。"""
import pathlib
import subprocess
import sys
import tempfile
import unittest

VERIFIER = pathlib.Path(__file__).with_name('verify-commit.py').resolve()


class VerifyCommitTests(unittest.TestCase):
	def test_bundle_formats_and_commit_mismatch(self):
		for object_format in ('sha1', 'sha256'):
			with self.subTest(object_format=object_format), tempfile.TemporaryDirectory() as directory:
				root = pathlib.Path(directory)
				subprocess.run(['git', 'init', '-q', '--object-format=' + object_format], cwd=root, check=True)
				(root / 'marker').write_text('verified\n')
				subprocess.run(['git', 'add', 'marker'], cwd=root, check=True)
				subprocess.run(['git', '-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
				                'commit', '-qm', 'fixture'], cwd=root, check=True)
				sha = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=root).strip()
				subprocess.run(['git', 'bundle', 'create', 'repo.bundle', 'HEAD'], cwd=root, check=True)
				bundle = (root / 'repo.bundle').read_bytes()
				check = root / 'check'
				check.write_text('#!/bin/sh\ntest "$(cat marker)" = verified\n')
				check.chmod(0o700)
				for requested, expected in ((sha, 0), (b'0' * len(sha), 1), (b'0' * 41, 1)):
					with self.subTest(requested=requested):
						header = requested + b' ' + str(len(bundle)).encode('ascii') + b'\n'
						result = subprocess.run([sys.executable, VERIFIER, '--server', check],
						                        input=header + bundle, capture_output=True)
						self.assertEqual(result.returncode, expected, result.stderr)
						self.assertEqual(result.stdout, b'OK\n' if expected == 0 else b'')


if __name__ == '__main__':
	unittest.main()
