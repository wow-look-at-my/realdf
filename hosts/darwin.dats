# The built binary on a real macOS host, checked against diskutil. CI runs it with --no-sandbox.
tests:
	- desc: the startup container agrees with diskutil
	  cmd: |
		set -eo pipefail
		/sbin/mount
		/usr/bin/hdiutil info
		"$REALDF" --explain | tee {outputs.report.txt}
		"$REALDF" --bytes | awk '$10 == "/" { print $2, $6 }' > {outputs.ours}
		diskutil info -plist / > {outputs.info.plist}
		size=$(plutil -extract APFSContainerSize raw {outputs.info.plist})
		free=$(plutil -extract APFSContainerFree raw {outputs.info.plist})
		read -r our_size our_free < {outputs.ours}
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
					- '(?m)^disk\d+ .* exact +/$'
					- '(?m)^TOTAL '

	- desc: a mounted disk image is inside its host and leaves the total alone
	  cmd: |
		set -eo pipefail
		hdiutil create -quiet -size 200m -fs APFS -volname realdfimage -type SPARSE {outputs.image}
		hdiutil attach -quiet {outputs.image}.sparseimage
		/usr/bin/hdiutil info
		"$REALDF" | tee {outputs.report.txt}
		hdiutil detach -quiet /Volumes/realdfimage
	  outputs:
		files:
			report.txt:
				match:
					- '(?m)^  disk\d+ .* exact +/Volumes/realdfimage +inside disk\d+; not added to the total'
					- 'nested rows left out: '
