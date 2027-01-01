// minimal KVM host: boots a bzImage with an initrd, serial out only. No devices, no host root.
#include <linux/kvm.h>
#include <asm/bootparam.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>
#include <fcntl.h>
#include <unistd.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <err.h>
#define MEM (768UL<<20)
static void*load(const char*p,size_t*n){int f=open(p,O_RDONLY);struct stat s;if(f<0||fstat(f,&s))err(1,"%s",p);*n=s.st_size;void*m=mmap(0,*n,PROT_READ,MAP_PRIVATE,f,0);if(m==MAP_FAILED)err(1,"mmap");return m;}
int main(int c,char**v){alarm(60);int k=open("/dev/kvm",O_RDWR);if(k<0)err(1,"kvm");int vm=ioctl(k,KVM_CREATE_VM,0);if(vm<0)err(1,"vm");
 ioctl(vm,KVM_SET_TSS_ADDR,0xfffbd000);uint64_t im=0xfffbc000;ioctl(vm,KVM_SET_IDENTITY_MAP_ADDR,&im);if(ioctl(vm,KVM_CREATE_IRQCHIP,0))err(1,"irqchip");struct kvm_pit_config pit={0};if(ioctl(vm,KVM_CREATE_PIT2,&pit))err(1,"pit");
 uint8_t*m=mmap(0,MEM,PROT_READ|PROT_WRITE,MAP_PRIVATE|MAP_ANONYMOUS|MAP_NORESERVE,-1,0);struct kvm_userspace_memory_region r={.memory_size=MEM,.userspace_addr=(uintptr_t)m};if(ioctl(vm,KVM_SET_USER_MEMORY_REGION,&r))err(1,"mem");
 size_t n,rn;uint8_t*b=load(v[1],&n),*rd=load(v[2],&rn);struct boot_params*bp=(void*)(m+0x10000);memcpy(&bp->hdr,b+0x1f1,sizeof bp->hdr);
 size_t off=(bp->hdr.setup_sects?bp->hdr.setup_sects:4)*512+512;memcpy(m+0x100000,b+off,n-off);
 size_t ra=(MEM-rn-(16<<20))&~0xfffUL;memcpy(m+ra,rd,rn);strcpy((char*)m+0x20000,"console=ttyS0 loglevel=3 nokaslr panic=-1 acpi=off pci=off printk.devkmsg=on");
 bp->hdr.type_of_loader=0xff;bp->hdr.loadflags|=LOADED_HIGH;bp->hdr.ramdisk_image=ra;bp->hdr.ramdisk_size=rn;bp->hdr.cmd_line_ptr=0x20000;bp->hdr.vid_mode=0xffff;
 bp->e820_table[0]=(struct boot_e820_entry){0,0x9fc00,1};bp->e820_table[1]=(struct boot_e820_entry){0x100000,MEM-0x100000,1};bp->e820_entries=2;
 int cpu=ioctl(vm,KVM_CREATE_VCPU,0);struct{struct kvm_cpuid2 h;struct kvm_cpuid_entry2 e[200];}cp={.h.nent=200};if(ioctl(k,KVM_GET_SUPPORTED_CPUID,&cp))err(1,"cpuid");if(ioctl(cpu,KVM_SET_CPUID2,&cp))err(1,"setcpuid");
 struct kvm_sregs s;ioctl(cpu,KVM_GET_SREGS,&s);struct kvm_segment*sg[]={&s.cs,&s.ds,&s.es,&s.fs,&s.gs,&s.ss};for(int i=0;i<6;i++){sg[i]->base=0;sg[i]->limit=~0u;sg[i]->g=1;sg[i]->db=1;}s.cs.selector=0x10;s.ds.selector=s.es.selector=s.ss.selector=0x18;s.cr0|=1;ioctl(cpu,KVM_SET_SREGS,&s);
 struct kvm_regs g={.rflags=2,.rip=0x100000,.rsi=0x10000};ioctl(cpu,KVM_SET_REGS,&g);
 int sz=ioctl(k,KVM_GET_VCPU_MMAP_SIZE,0);struct kvm_run*q=mmap(0,sz,PROT_READ|PROT_WRITE,MAP_SHARED,cpu,0);
 for(;;){if(ioctl(cpu,KVM_RUN,0)<0)err(1,"run");switch(q->exit_reason){case KVM_EXIT_IO:{uint8_t*d=(uint8_t*)q+q->io.data_offset;if(q->io.direction==KVM_EXIT_IO_OUT){if(q->io.port==0x3f8){fwrite(d,q->io.size,q->io.count,stdout);fflush(stdout);}else if(q->io.port==0x64&&*d==0xfe)return 0;}else{memset(d,q->io.port>=0x3f8&&q->io.port<0x400?0:0xff,q->io.size*q->io.count);if(q->io.port==0x3fd)*d=0x60;}break;}
  case KVM_EXIT_MMIO:if(!q->mmio.is_write)memset(q->mmio.data,0xff,8);break;case KVM_EXIT_SHUTDOWN:puts("\n[guest shutdown]");return 0;default:printf("\n[exit %d]\n",q->exit_reason);return 1;}}}
