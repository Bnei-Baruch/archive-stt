#!/bin/bash
# fetch.sh < tsv (cu, file uid, name, type): pictures to data/<cu>/pics/<file uid>/, the first video to data/<cu>/video.mp4
D=/home/archive-stt/probe/drawings/data
while IFS=$'\t' read cu fu name t; do
  mkdir -p $D/$cu/pics
  if [ "$t" = image ]; then
    mkdir -p $D/$cu/pics/$fu
    case "$name" in
      *.zip) curl -sSL -o $D/$cu/$fu.zip https://cdn.kabbalahmedia.info/$fu
             python3 -c 'import zipfile,sys,os; z=zipfile.ZipFile(sys.argv[1]); [open(os.path.join(sys.argv[2],os.path.basename(n)),"wb").write(z.read(n)) for n in z.namelist() if not n.endswith("/")]' $D/$cu/$fu.zip $D/$cu/pics/$fu ;;
      *) curl -sSL -o "$D/$cu/pics/$fu/$name" https://cdn.kabbalahmedia.info/$fu ;;
    esac
  elif [ ! -s $D/$cu/video.mp4 ]; then
    curl -sSL -o $D/$cu/video.mp4 https://cdn.kabbalahmedia.info/$fu
  fi
done
for c in "$@"; do
  echo "$c: $(find $D/$c/pics -type f | wc -l) pics; $(ffprobe -v error -show_entries stream=width,height -show_entries format=duration -of csv=p=0 $D/$c/video.mp4 | tr '\n' ' ')"
  for f in $(find $D/$c/pics -type f | head -40); do python3 -c 'import sys;from struct import unpack' 2>/dev/null; done
done
