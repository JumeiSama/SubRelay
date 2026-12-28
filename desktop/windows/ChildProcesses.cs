using System;
using System.ComponentModel;
using System.Diagnostics;
using System.Net;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;

namespace SubRelay
{
    // Windows 没有 Unix 父进程退出时的信号机制。把数据库、网关及其派生进程放入
    // 独立的 Job 中，正常时由应用按顺序关闭，启动器崩溃时由系统回收，避免端口被遗留进程占用。
    // WebView2 和用户打开的默认浏览器不加入这个 Job。
    internal sealed class ChildProcesses : IDisposable
    {
        [StructLayout(LayoutKind.Sequential)]
        private struct BasicLimits
        {
            public long ProcessTime, JobTime;
            public uint Flags;
            public UIntPtr MinWorkingSet, MaxWorkingSet;
            public uint ActiveProcessLimit;
            public UIntPtr Affinity;
            public uint Priority, Scheduling;
        }

        [StructLayout(LayoutKind.Sequential)]
        private struct ExtendedLimits
        {
            public BasicLimits Basic;
            public ulong Reads, Writes, Others, ReadBytes, WrittenBytes, OtherBytes;
            public UIntPtr ProcessMemory, JobMemory, PeakProcessMemory, PeakJobMemory;
        }

        [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
        private static extern SafeFileHandle CreateJobObject(IntPtr security, string name);

        [DllImport("kernel32.dll", SetLastError = true)]
        private static extern bool SetInformationJobObject(SafeFileHandle job, int kind, ref ExtendedLimits limits, int size);

        [DllImport("kernel32.dll", SetLastError = true)]
        private static extern bool AssignProcessToJobObject(SafeFileHandle job, IntPtr process);

        private readonly SafeFileHandle job = CreateJobObject(IntPtr.Zero, null);

        internal ChildProcesses()
        {
            var limits = new ExtendedLimits();
            limits.Basic.Flags = 0x2000; // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
            if (job.IsInvalid || !SetInformationJobObject(job, 9, ref limits, Marshal.SizeOf(limits)))
                throw new Win32Exception(Marshal.GetLastWin32Error());
        }

        internal Process Start(ProcessStartInfo info)
        {
            var process = Process.Start(info);
            try
            {
                // pg_ctl status 等短命命令有可能在分配前就已返回，保留真实退出码供调用方判断。
                if (!AssignProcessToJobObject(job, process.Handle) && !process.HasExited)
                    throw new InvalidOperationException("无法独立管理本机服务：" + process.ProcessName);
                return process;
            }
            catch
            {
                try { if (!process.HasExited) process.Kill(); }
                finally { process.Dispose(); }
                throw;
            }
        }

        public void Dispose() { job.Dispose(); }

        [DllImport("iphlpapi.dll")]
        private static extern uint GetExtendedTcpTable(IntPtr table, ref int size, bool sorted, int family, int kind, int reserved);

        // 选端口与子进程完成绑定之间有时间差。发送密码或给页面注入会话前，确认 IPv4
        // 回环监听者就是刚启动的进程，避免恰好有其他程序抢占了探测时可用的端口。
        internal static bool OwnsListener(Process owner, int port)
        {
            if (owner == null || owner.HasExited) return false;
            const int AF_INET = 2, TCP_TABLE_OWNER_PID_LISTENER = 3;
            int length = 0;
            if (GetExtendedTcpTable(IntPtr.Zero, ref length, false, AF_INET, TCP_TABLE_OWNER_PID_LISTENER, 0) != 122)
                return false; // ERROR_INSUFFICIENT_BUFFER 是第一次询问缓冲区长度时的预期返回值。
            IntPtr buffer = Marshal.AllocHGlobal(length);
            try
            {
                if (GetExtendedTcpTable(buffer, ref length, false, AF_INET, TCP_TABLE_OWNER_PID_LISTENER, 0) != 0)
                    return false; // 两次询问之间可能有新的监听者，留给下一次探测。
                int count = Marshal.ReadInt32(buffer);
                for (int i = 0; i < count; i++)
                {
                    // MIB_TCPROW_OWNER_PID 由 6 个 DWORD 组成，地址和端口以网络字节序存储。
                    IntPtr row = IntPtr.Add(buffer, 4 + i * 24);
                    if (Marshal.ReadInt32(row, 4) == IPAddress.HostToNetworkOrder(0x7f000001)
                        && (ushort)IPAddress.NetworkToHostOrder(Marshal.ReadInt16(row, 8)) == port
                        && Marshal.ReadInt32(row, 20) == owner.Id)
                        return !owner.HasExited;
                }
                return false;
            }
            finally { Marshal.FreeHGlobal(buffer); }
        }
    }
}
