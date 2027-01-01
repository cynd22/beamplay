// guest init: loads vkms, leases an ORDINARY connector, lights it through the lease
#include <stdio.h>
#include <string.h>
#include <stdlib.h>
#include <stdint.h>
#include <stdarg.h>
#include <unistd.h>
#include <fcntl.h>
#include <errno.h>
#include <sys/mount.h>
#include <sys/stat.h>
#include <sys/ioctl.h>
#include <sys/syscall.h>
#include <sys/reboot.h>
#include <sys/utsname.h>
#include <sys/mman.h>
#include <drm/drm.h>
#include <drm/drm_mode.h>
static int k;
static void P(const char*f,...){char b[400];va_list a;va_start(a,f);int n=snprintf(b,20,"<2>LT: ");n+=vsnprintf(b+n,sizeof b-n,f,a);write(k,b,n);va_end(a);usleep(20000);}
static int I(int fd,unsigned long r,void*p){int x=ioctl(fd,r,p);return x<0?-errno:x;}
static uint32_t conns[8],crtcs[8],planes[32];static int nc,nr,np;
static uint64_t prop(int fd,uint32_t o,uint32_t t,const char*name,uint32_t*id,uint32_t*fl){
 uint32_t ids[64];uint64_t v[64];struct drm_mode_obj_get_properties g={.props_ptr=(uintptr_t)ids,.prop_values_ptr=(uintptr_t)v,.count_props=64,.obj_id=o,.obj_type=t};
 if(I(fd,DRM_IOCTL_MODE_OBJ_GETPROPERTIES,&g)<0)return -1;
 for(unsigned i=0;i<g.count_props;i++){struct drm_mode_get_property p={.prop_id=ids[i]};if(I(fd,DRM_IOCTL_MODE_GETPROPERTY,&p)<0)continue;if(!strcmp(p.name,name)){if(id)*id=ids[i];if(fl)*fl=p.flags;return v[i];}}
 return -1;}
static void res(int fd){struct drm_mode_card_res r={.crtc_id_ptr=(uintptr_t)crtcs,.connector_id_ptr=(uintptr_t)conns,.count_crtcs=8,.count_connectors=8};uint32_t e[8],f[8];r.encoder_id_ptr=(uintptr_t)e;r.count_encoders=8;r.fb_id_ptr=(uintptr_t)f;r.count_fbs=8;
 int x=I(fd,DRM_IOCTL_MODE_GETRESOURCES,&r);nc=x<0?0:r.count_connectors;nr=x<0?0:r.count_crtcs;
 struct drm_mode_get_plane_res p={.plane_id_ptr=(uintptr_t)planes,.count_planes=32};x=I(fd,DRM_IOCTL_MODE_GETPLANERESOURCES,&p);np=x<0?0:p.count_planes;}
static int lease(int fd,uint32_t*o,int n,uint32_t*lid){struct drm_mode_create_lease c={.object_ids=(uintptr_t)o,.object_count=n,.flags=O_CLOEXEC};int x=I(fd,DRM_IOCTL_MODE_CREATE_LEASE,&c);if(x<0)return x;if(lid)*lid=c.lessee_id;return c.fd;}
int main(){mount("devtmpfs","/dev","devtmpfs",0,0);mount("sysfs","/sys","sysfs",0,0);k=open("/dev/kmsg",O_WRONLY);
 struct utsname u;uname(&u);P("guest kernel %s %s",u.release,u.version);
 int m=open("/vkms.ko",O_RDONLY);int x=syscall(SYS_finit_module,m,"enable_writeback=0",0);P("load vkms: %d errno=%d",x,x?errno:0);
 int fd=-1;for(int i=0;i<50&&fd<0;i++){fd=open("/dev/dri/card0",O_RDWR);usleep(100000);}P("open card0 fd=%d",fd);if(fd<0)goto out;
 struct drm_set_client_cap c={DRM_CLIENT_CAP_UNIVERSAL_PLANES,1};I(fd,DRM_IOCTL_SET_CLIENT_CAP,&c);c.capability=DRM_CLIENT_CAP_ATOMIC;I(fd,DRM_IOCTL_SET_CLIENT_CAP,&c);
 P("lessor is master: SET_MASTER -> %d",I(fd,DRM_IOCTL_SET_MASTER,0));
 res(fd);P("lessor sees connectors=%d crtcs=%d planes=%d",nc,nr,np);
 uint32_t fl=0;uint64_t nd=prop(fd,conns[0],DRM_MODE_OBJECT_CONNECTOR,"non-desktop",0,&fl);P("connector %u non-desktop=%llu immutable=%d  (ordinary desktop connector)",conns[0],(unsigned long long)nd,!!(fl&DRM_MODE_PROP_IMMUTABLE));
 uint32_t pl=0;for(int i=0;i<np;i++)if(prop(fd,planes[i],DRM_MODE_OBJECT_PLANE,"type",0,0)==1){pl=planes[i];break;}
 uint32_t o[3]={conns[0],crtcs[0],pl},lid=0;
 int fd2=open("/dev/dri/card0",O_RDWR);P("control: lease asked by a NON-master -> %d (want -13 EACCES)",lease(fd2,o,3,0));
 P("control: lease without a crtc -> %d (want -22 EINVAL)",lease(fd,o,1,0));
 int l=lease(fd,o,3,&lid);P("LEASE of ordinary connector+crtc+plane -> %d lessee_id=%u (>=0 means granted)",l,lid);if(l<0)goto out;
 P("control: lease same objects again -> %d (want -16 EBUSY)",lease(fd,o,3,0));
 c.capability=DRM_CLIENT_CAP_UNIVERSAL_PLANES;I(l,DRM_IOCTL_SET_CLIENT_CAP,&c);c.capability=DRM_CLIENT_CAP_ATOMIC;I(l,DRM_IOCTL_SET_CLIENT_CAP,&c);
 res(l);P("lessee sees connectors=%d crtcs=%d planes=%d (first %u %u %u)",nc,nr,np,conns[0],crtcs[0],planes[0]);
 struct drm_mode_modeinfo md[64];uint32_t e[8];memset(md,0,sizeof md);struct drm_mode_get_connector gc={.connector_id=o[0]};I(l,DRM_IOCTL_MODE_GETCONNECTOR,&gc);
 int want=gc.count_modes>64?0:gc.count_modes;struct drm_mode_get_connector g2={.connector_id=o[0],.modes_ptr=(uintptr_t)md,.count_modes=want,.encoders_ptr=(uintptr_t)e,.count_encoders=gc.count_encoders>8?8:gc.count_encoders};x=I(l,DRM_IOCTL_MODE_GETCONNECTOR,&g2);
 P("modes via lease: %d, first %s",want,md[0].name);
 struct drm_mode_create_dumb d={.width=md[0].hdisplay,.height=md[0].vdisplay,.bpp=32};x=I(l,DRM_IOCTL_MODE_CREATE_DUMB,&d);
 struct drm_mode_fb_cmd2 fb={.width=d.width,.height=d.height,.pixel_format=0x34325258,.handles={d.handle},.pitches={d.pitch}};int y=I(l,DRM_IOCTL_MODE_ADDFB2,&fb);P("dumb buffer -> %d, addfb2 -> %d",x,y);
 struct drm_mode_create_blob bl={.data=(uintptr_t)&md[0],.length=sizeof md[0]};I(l,DRM_IOCTL_MODE_CREATEPROPBLOB,&bl);
 uint32_t objs[3]={o[0],o[1],o[2]},cnt[3]={1,2,10},pr[13];uint64_t v[13];
 prop(l,o[0],DRM_MODE_OBJECT_CONNECTOR,"CRTC_ID",&pr[0],0);v[0]=o[1];
 prop(l,o[1],DRM_MODE_OBJECT_CRTC,"MODE_ID",&pr[1],0);v[1]=bl.blob_id;prop(l,o[1],DRM_MODE_OBJECT_CRTC,"ACTIVE",&pr[2],0);v[2]=1;
 const char*n[10]={"FB_ID","CRTC_ID","CRTC_X","CRTC_Y","CRTC_W","CRTC_H","SRC_X","SRC_Y","SRC_W","SRC_H"};uint64_t w[10]={fb.fb_id,o[1],0,0,d.width,d.height,0,0,(uint64_t)d.width<<16,(uint64_t)d.height<<16};
 for(int i=0;i<10;i++){prop(l,o[2],DRM_MODE_OBJECT_PLANE,n[i],&pr[3+i],0);v[3+i]=w[i];}
 struct drm_mode_atomic a={.flags=DRM_MODE_ATOMIC_ALLOW_MODESET,.count_objs=3,.objs_ptr=(uintptr_t)objs,.count_props_ptr=(uintptr_t)cnt,.props_ptr=(uintptr_t)pr,.prop_values_ptr=(uintptr_t)v};
 x=I(l,DRM_IOCTL_MODE_ATOMIC,&a);P("atomic modeset THROUGH THE LEASE -> %d",x);
 P("crtc ACTIVE read back by lessor = %llu",(unsigned long long)prop(fd,o[1],DRM_MODE_OBJECT_CRTC,"ACTIVE",0,0));
 struct drm_mode_revoke_lease rv={.lessee_id=lid};P("revoke -> %d",I(fd,DRM_IOCTL_MODE_REVOKE_LEASE,&rv));
 P("control: atomic after revoke -> %d (want <0)",I(l,DRM_IOCTL_MODE_ATOMIC,&a));
out:P("DONE");sleep(1);reboot(RB_AUTOBOOT);for(;;)pause();}
