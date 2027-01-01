#!/bin/sh
# Generates all Phase-0 clips into ./clips. Usage: sh tools/phase0/make_patterns.sh
set -e
here=$(dirname "$0"); out=${1:-clips}; mkdir -p "$out"
python3 -I "$here/make_patterns.py" "$out"
# T2: 1-px checkerboard at panel resolution (fractional-scale resampling check)
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "color=black:s=3840x2160,format=gray" -vf "geq=lum='255*mod(X+Y\,2)'" -frames:v 1 -update 1 "$out/t2_checker_1px.png"
# T6: scanline-uniformity source: 480 lines, alternating 1-line white/grey stripes + ramp
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "color=black:s=720x480:r=60000/1001,format=gray" -vf "geq=lum='if(lt(X\,360)\,if(mod(Y\,2)\,235\,16)\,16+219*Y/479)',format=yuv420p,setsar=8/9,setparams=color_primaries=smpte170m:color_trc=bt709:colorspace=smpte170m:range=tv" -t 10 -c:v ffv1 -color_primaries smpte170m -color_trc bt709 -colorspace smpte170m -color_range tv "$out/t6_scanlines_480p.mkv"
# Motion: 59.94p and 23.976p scrolling test cards (cadence / beam checks)
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "testsrc2=s=1920x1080:r=60000/1001" -vf "scroll=h=0.002,format=yuv420p,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv" -t 30 -c:v libx264 -crf 12 -preset fast -color_primaries bt709 -color_trc bt709 -colorspace bt709 "$out/m_scroll_5994p.mkv"
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "testsrc2=s=1920x1080:r=24000/1001" -vf "scroll=h=0.005,format=yuv420p,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv" -t 30 -c:v libx264 -crf 12 -preset fast -color_primaries bt709 -color_trc bt709 -colorspace bt709 "$out/m_scroll_23976p.mkv"
# 480i: interlaced NTSC-style clip (deinterlace path)
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "testsrc2=s=720x480:r=60000/1001" -vf "scroll=h=0.004,tinterlace=mode=interleave_top,setfield=tff,format=yuv420p,setparams=color_primaries=smpte170m:color_trc=bt709:colorspace=smpte170m:range=tv" -t 20 -c:v mpeg2video -q:v 2 -flags +ilme+ildct -field_order tt -aspect 4:3 -color_primaries smpte170m -color_trc bt709 -colorspace smpte170m "$out/m_480i.mkv"
# Fixtures for the DVD-tube tests (tube_test.go): flat grey ~160 and SMPTE bars
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "color=0xA0A0A0:s=1920x1080:r=24000/1001" -vf "format=yuv420p,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv" -t 2 -c:v libx264 -crf 12 -preset fast "$out/grey_flat_160.mkv"
ffmpeg -hide_banner -loglevel error -y -f lavfi -i "smptebars=s=256x144:r=1000" -vf "format=yuv420p,setparams=range=tv" -t 1 -c:v ffv1 "$out/a3_smpte_bars.mkv"
echo "clips in $out:"; ls -la "$out"
