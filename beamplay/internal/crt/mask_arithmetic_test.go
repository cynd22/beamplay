package crt_test

import (
	"beamplay/internal/config"
	"beamplay/internal/look"
	"fmt"
	"strings"
	"testing"
)

// Only the vector operations used by the extracted mask functions. Each
// component is an ordinary float; sampling, modulo and integer tile arithmetic
// come directly from the real GLSL body, rather than a second hand port.
func maskShaderCPP(t *testing.T) string {
	t.Helper()
	return `
#include <cmath>
#include <cstdio>
#include <algorithm>
using std::max;
using std::min;
using std::floor;
float clamp(float v,float lo,float hi) { return std::clamp(v,lo,hi); }
struct ivec2 { int x,y; ivec2(int a,int b):x(a),y(b){} };
struct vec3 {
    float r,g,b;
    float& operator[](int i) { return i==0?r:(i==1?g:b); }
    vec3(float v=0):r(v),g(v),b(v){}
    vec3(float a,float c,float d):r(a),g(c),b(d){}
};
vec3 operator+(vec3 a,vec3 b) { return {a.r+b.r,a.g+b.g,a.b+b.b}; }
vec3 operator-(vec3 a,vec3 b) { return {a.r-b.r,a.g-b.g,a.b-b.b}; }
vec3 operator*(vec3 a,vec3 b) { return {a.r*b.r,a.g*b.g,a.b*b.b}; }
vec3& operator*=(vec3& a,vec3 b) { a=a*b; return a; }
vec3 operator/(vec3 a,vec3 b) { return {a.r/b.r,a.g/b.g,a.b/b.b}; }
vec3& operator/=(vec3& a,vec3 b) { a=a/b; return a; }
vec3 max(vec3 a,vec3 b) { return {max(a.r,b.r),max(a.g,b.g),max(a.b,b.b)}; }
vec3 min(vec3 a,vec3 b) { return {min(a.r,b.r),min(a.g,b.g),min(a.b,b.b)}; }
vec3 equal(vec3 a,vec3 b) { return {float(a.r==b.r),float(a.g==b.g),float(a.b==b.b)}; }
vec3 mix(vec3 a,vec3 b,vec3 w) { return a*(vec3(1)-w)+b*w; }
vec3 mix(vec3 a,vec3 b,float w) { return a*(1-w)+b*w; }
vec3 clamp(vec3 v,float lo,float hi) { return {clamp(v.r,lo,hi),clamp(v.g,lo,hi),clamp(v.b,lo,hi)}; }
float mod(float a,float b) { return a-b*std::floor(a/b); }
float U_MASK_TYPE=0, U_MASK_SIZE=2, U_MASK_STRIPE=2, U_MASK_CELL=4;
float U_MASK_CUT=1, U_MASK_STRENGTH=1;
` + shaderFunctionForCPP(t, "mask.glsl", "mask_pattern") + "\n" +
		shaderFunctionForCPP(t, "mask.glsl", "mask_pattern_mean") + "\n" +
		shaderFunctionForCPP(t, "mask.glsl", "grille_of") + "\n"
}

func TestFractionalMaskMatchesItsCPUMirror(t *testing.T) {
	for _, size := range []float64{1, 2, 3, 1.5, 2.5, 3.25} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			if _, err := config.Read(strings.NewReader(fmt.Sprintf("mask_size = %g\n", size))); err != nil {
				t.Fatal(err)
			}
			program := maskShaderCPP(t) + fmt.Sprintf(`
int main() {
    U_MASK_SIZE=%.9g;
    for(int x=0;x<16;x++) {
        vec3 p=mask_pattern(ivec2(x,0));
        std::printf("%%d %%g %%g %%g\n",x,p.r,p.g,p.b);
    }
}`, float32(size))
			for _, line := range strings.Split(strings.TrimSpace(runShaderCPP(t, program)), "\n") {
				var x int
				var shader [3]float64
				if _, err := fmt.Sscan(line, &x, &shader[0], &shader[1], &shader[2]); err != nil {
					t.Fatal(err)
				}
				if mirror := look.MaskPattern(look.MaskMG, size, 0, 0, x, 0); mirror != shader {
					t.Fatalf("accepted mask_size=%g x=%d: actual shader body=%v; CPU mirror=%v", size, x, shader, mirror)
				}
			}
		})
	}
}
