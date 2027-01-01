#!/bin/sh
# Describe a video file without displaying anything. Usage: sh tools/characterise.sh FILE
# Prints stream geometry, colour tags, frame rate, and an interlace/telecine verdict.
f="$1"; [ -f "$f" ] || { echo "usage: $0 FILE"; exit 1; }
echo "== streams"
ffprobe -v error -select_streams v:0 -show_entries stream=codec_name,width,height,sample_aspect_ratio,display_aspect_ratio,pix_fmt,r_frame_rate,avg_frame_rate,field_order,color_range,color_space,color_transfer,color_primaries -of default=nw=1 "$f"
dur=$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$f" | cut -d. -f1)
ss=$(( ${dur:-0} > 600 ? 300 : ${dur:-0} / 10 ))
echo "== interlace detection (idet, up to 2000 frames from ${ss}s in)"
ffmpeg -hide_banner -nostats -ss "$ss" -i "$f" -an -sn -vf idet -frames:v 2000 -f null - 2>&1 | grep -E "Multi frame detection|Repeated Fields"
echo "== reading it:"
echo " mostly TFF/BFF            -> true interlaced video: bwdif to field rate (59.94p)"
echo " mostly Progressive, 29.97 -> check 'Repeated Fields'; many repeats = telecined film: inverse telecine to 23.976"
echo " Progressive 23.976        -> already film rate: 72 Hz CRT preset"
