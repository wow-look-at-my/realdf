# The built binary on a real Windows host, checked against Get-Volume. CI runs it with --no-sandbox.
tests:
	- desc: the C volume agrees with Get-Volume
	  cmd: |
		set -eo pipefail
		mountvol || true
		fsutil fsinfo volumeinfo 'C:\' || true
		net use
		MSYS_NO_PATHCONV=1 reg query 'HKLM\SYSTEM\CurrentControlSet\Services\disk\Enum'
		"$REALDF" --explain | tee {outputs.report.txt}
		"$REALDF" --bytes | awk '$1 == "C:" { print $2, $6 }' > {outputs.ours}
		read -r our_size our_free < {outputs.ours}
		size=$(powershell -NoProfile -Command '(Get-Volume C).Size' | tr -d '\r')
		free=$(powershell -NoProfile -Command '(Get-Volume C).SizeRemaining' | tr -d '\r')
		echo "ours $our_size $our_free theirs $size $free"
		awk -v a="$our_size" -v b="$size" 'BEGIN { d = a - b; if (d < 0) d = -d; print (a > 0 && d < 1e6) ? "size agrees" : "size differs" }'
		awk -v a="$our_free" -v b="$free" 'BEGIN { d = a - b; if (d < 0) d = -d; print (a > 0 && d < 2e9) ? "free agrees" : "free differs" }'
	  outputs:
		stdout:
			- 'size agrees'
			- 'free agrees'
		files:
			report.txt:
				match:
					- '(?m)^C: .* exact +C:'
					- '(?m)^C:: ntfs, exact'
					- '(?m)^TOTAL '
