# The built binary on a real Linux host, checked against df. CI runs it with --no-sandbox.
tests:
	- desc: the root filesystem agrees with df
	  cmd: |
		set -eo pipefail
		"$REALDF" --explain | tee {outputs.report.txt}
		ours=$("$REALDF" --bytes | awk '$10 == "/" { print $6 }')
		theirs=$(df -B1 --output=avail / | tail -1 | tr -d ' ')
		echo "ours $ours theirs $theirs"
		awk -v a="$ours" -v b="$theirs" 'BEGIN { d = a - b; if (d < 0) d = -d; print (a > 0 && d < 1e9) ? "free agrees" : "free differs" }'
	  outputs:
		stdout:
			- 'free agrees'
		files:
			report.txt:
				match:
					- '(?m)^\S+ .* exact +/$'
					- '(?m)^TOTAL '
