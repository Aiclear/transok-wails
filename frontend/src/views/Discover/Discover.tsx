import BackBtn from '@/components/BackBtn/BacKBtn'
import React, { useEffect, useState, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { GetDiscoverList } from '@wa/handlers/DiscoverHandler'
import { handlers } from '@wa/models'
import { cn } from '@/lib/utils'
import { BrowserOpenURL } from '@runtime/runtime'
import { GetLocalIp } from '@wa/services/SystemService'
import { SelectFiles, GetFile, SelectDirectory } from '@wa/services/fileService'
import { FileInfo } from '@/components/Uploader/Uploader'
import { calcFileSize } from '@/utils/file.util'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { useConfirm } from '@/provider/confirm.provider'

const POLLING_INTERVAL = 1000

export interface TransferTask {
  taskID: string
  direction: string
  status: string
  peerAddress: string
  peerName: string
  totalSize: number
  transferredSize: number
  currentFile: string
  currentProgress: number
  speed: number
  errorMsg?: string
}

const Discover: React.FC = () => {
  const { t } = useTranslation()
  const [discoverList, setDiscoverList] = useState<handlers.DiscoverDevice[]>([])
  const [error, setError] = useState<string>('')
  const timerRef = useRef<number>()
  const [ip, setIp] = useState<string>('')
  const [selectedFiles, setSelectedFiles] = useState<FileInfo[]>([])
  const [selectedDevice, setSelectedDevice] = useState<handlers.DiscoverDevice | null>(null)
  const [isSending, setIsSending] = useState(false)
  const [showSendDialog, setShowSendDialog] = useState(false)
  const [transferTasks, setTransferTasks] = useState<TransferTask[]>([])
  const { confirm, slotConfirm } = useConfirm()
  const pollingRef = useRef<number>()

  const deviceIcons = [
    {
      icon: 'i-tabler:brand-apple',
      type: 'darwin'
    },
    {
      icon: 'i-tabler:brand-windows',
      type: 'windows'
    },
    {
      icon: 'i-tabler:device-desktop',
      type: 'other'
    }
  ]

  const getDiscoverList = async () => {
    try {
      const list = await GetDiscoverList()
      setDiscoverList(list || [])
      setError('')
    } catch (err) {
      console.error('Failed to fetch discover list:', err)
      setError(t('discover.fetchError'))
    }

    timerRef.current = window.setTimeout(getDiscoverList, POLLING_INTERVAL)
  }

  const fetchTransferTasks = async () => {
    try {
      const port = localStorage.getItem('port') || '9482'
      const response = await fetch(`http://127.0.0.1:${port}/api/transfer/tasks`)
      const result = await response.json()
      if (result.success) {
        setTransferTasks(result.data || [])
      }
    } catch (err) {
      console.error('Failed to fetch transfer tasks:', err)
    }
  }

  const startTaskPolling = () => {
    const poll = async () => {
      await fetchTransferTasks()
      pollingRef.current = window.setTimeout(poll, 500)
    }
    poll()
  }

  const stopTaskPolling = () => {
    if (pollingRef.current) {
      clearTimeout(pollingRef.current)
    }
  }

  const handleSelectFiles = async () => {
    try {
      const filePaths = await SelectFiles()
      if (!filePaths || filePaths.length === 0) return

      const files = await Promise.all(
        filePaths.map(async (path) => {
          return await GetFile(path)
        })
      )
      const validFiles = files.filter(f => f !== null) as FileInfo[]
      setSelectedFiles(prev => [...prev, ...validFiles])
    } catch (error) {
      console.error('Failed to select files:', error)
      toast.error(t('discover.selectFilesToSend'))
    }
  }

  const handleSelectDirectory = async () => {
    try {
      const dirPath = await SelectDirectory()
      if (!dirPath) return

      const dirInfo = await GetFile(dirPath)
      if (dirInfo) {
        setSelectedFiles(prev => [...prev, dirInfo])
      }
    } catch (error) {
      console.error('Failed to select directory:', error)
      toast.error('Failed to select directory')
    }
  }

  const handleSendToDevice = (device: handlers.DiscoverDevice) => {
    if (selectedFiles.length === 0) {
      toast.error(t('discover.selectFilesToSend'))
      return
    }
    setSelectedDevice(device)
    setShowSendDialog(true)
  }

  const confirmSend = async () => {
    if (!selectedDevice || selectedFiles.length === 0) return

    setIsSending(true)
    setShowSendDialog(false)

    try {
      const port = localStorage.getItem('port') || '9482'
      
      const createResponse = await fetch(`http://127.0.0.1:${port}/api/transfer/create`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({
          peerAddress: selectedDevice.address,
          peerName: selectedDevice.uname,
          filePaths: selectedFiles.map(f => f.Path)
        })
      })

      const createResult = await createResponse.json()
      if (!createResult.success) {
        throw new Error(createResult.msg || 'Failed to create transfer task')
      }

      const taskID = createResult.data.taskID
      
      const startResponse = await fetch(`http://127.0.0.1:${port}/api/transfer/start`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ taskID })
      })

      const startResult = await startResponse.json()
      if (!startResult.success) {
        throw new Error(startResult.msg || 'Failed to start transfer')
      }

      toast.success(t('discover.sending'))
      setSelectedFiles([])
      setSelectedDevice(null)
    } catch (err: any) {
      console.error('Send failed:', err)
      toast.error(err.message || t('discover.sendFailed'))
    } finally {
      setIsSending(false)
    }
  }

  const getStatusColor = (status: string) => {
    switch (status) {
      case 'completed':
        return 'text-green-500'
      case 'transferring':
        return 'text-pri'
      case 'failed':
      case 'rejected':
      case 'cancelled':
        return 'text-red-500'
      default:
        return 'text-text2'
    }
  }

  const getStatusText = (status: string) => {
    return t(`transfer.status.${status}`) || status
  }

  const getDirectionIcon = (direction: string) => {
    return direction === 'send' ? 'i-tabler:arrow-up' : 'i-tabler:arrow-down'
  }

  const setSelfIp = async () => {
    const localIp = await GetLocalIp([])
    setIp(localIp)
  }

  const removeFile = (filePath: string) => {
    setSelectedFiles(selectedFiles.filter(f => f.Path !== filePath))
  }

  const clearFiles = () => {
    setSelectedFiles([])
  }

  useEffect(() => {
    setSelfIp()
    getDiscoverList()
    startTaskPolling()

    return () => {
      if (timerRef.current) {
        clearTimeout(timerRef.current)
      }
      stopTaskPolling()
    }
  }, [])

  return (
    <div className="flex-1 flex flex-col overflow-hidden">
      <header className="flex items-center">
        <div className="flex-1 flex items-center">
          <BackBtn />
          <h1 className="font-900 text-(6 text) line-height-1em ml-2">{t('discover.title')}</h1>
        </div>
        <div className="flex items-center gap-2">
          <Button
            size="sm"
            variant="outline"
            onClick={handleSelectDirectory}
            disabled={isSending}>
            <div className="i-tabler:folder-plus mr-1"></div>
            选择目录
          </Button>
          <Button
            size="sm"
            variant="destructive"
            onClick={handleSelectFiles}
            disabled={isSending}>
            <div className="i-tabler:file-plus mr-1"></div>
            {t('discover.selectFiles')}
          </Button>
          <div className="i-tabler:loader text-(pri 5) animate-spin animate-duration-2000"></div>
        </div>
      </header>

      {selectedFiles.length > 0 && (
        <div className="mt-3 p-3 border-2 border-solid border-border rounded-lg">
          <div className="flex items-center justify-between mb-2">
            <span className="font-bold text-(4 text)">
              {t('home.upload.fileList')} ({selectedFiles.length})
            </span>
            <div
              className="cursor-pointer text-text2 hover:text-pri"
              onClick={clearFiles}>
              <div className="i-tabler:trash"></div>
            </div>
          </div>
          <div className="flex flex-col gap-1 max-h-24 overflow-auto">
            {selectedFiles.map((file, idx) => (
              <div key={idx} className="flex items-center justify-between text-(3.5 text2)">
                <span className="truncate flex items-center gap-1">
                  {file.IsDir && <div className="i-tabler:folder text-pri min-h-3.5 min-w-3.5"></div>}
                  <span>{file.Name}</span>
                  {file.IsDir && <span className="text-(2.5 text-pri/70)">(目录)</span>}
                </span>
                <div className="flex items-center gap-2">
                  <span>{calcFileSize(file.Size)}</span>
                  <div
                    className="cursor-pointer hover:text-red-500"
                    onClick={() => removeFile(file.Path)}>
                    <div className="i-tabler:x"></div>
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      <main className="flex-1 overflow-auto my-4 hide-scrollbar">
        <div>
          {transferTasks.length > 0 && (
            <div className="mb-4">
              <h2 className="font-bold text-(5 text) mb-2">{t('transfer.title')}</h2>
              <div className="flex flex-col gap-2">
                {transferTasks.map((task) => (
                  <div
                    key={task.taskID}
                    className="border-2 border-solid border-border rounded-lg p-2">
                    <div className="flex items-center justify-between">
                      <div className="flex items-center gap-2">
                        <div className={cn(getDirectionIcon(task.direction), 'text-text')}></div>
                        <div>
                          <p className="font-bold text-(3.5 text)">
                            {task.direction === 'send'
                              ? `${t('transfer.to')}: ${task.peerName}`
                              : `${t('transfer.from')}: ${task.peerName}`}
                          </p>
                          <p className="text-(3 text2)">
                            {calcFileSize(task.transferredSize)} / {calcFileSize(task.totalSize)}
                          </p>
                        </div>
                      </div>
                      <span className={cn('font-bold text-(3 text)', getStatusColor(task.status))}>
                        {getStatusText(task.status)}
                      </span>
                    </div>
                    {task.status === 'transferring' && (
                      <div className="mt-2">
                        <div className="w-full h-1.5 bg-border rounded-full overflow-hidden">
                          <div
                            className="h-full bg-pri rounded-full transition-all duration-200"
                            style={{ width: `${task.currentProgress}%` }}></div>
                        </div>
                        <p className="text-(2.5 text2) mt-1 truncate">
                          {task.currentFile}
                          {task.speed > 0 && ` • ${calcFileSize(task.speed)}/s`}
                        </p>
                      </div>
                    )}
                    {task.errorMsg && (
                      <p className="text-(2.5 text-red-500) mt-1">{task.errorMsg}</p>
                    )}
                  </div>
                ))}
              </div>
            </div>
          )}

          {!discoverList?.length && (
            <div className="flex-center px-2 py-6 flex-col">
              <div className="i-tabler:playlist-x text-12 text-text2"></div>
              <p className="text-4 text-text2">{t('discover.noDevices')}</p>
            </div>
          )}

          {discoverList.map((device, index) => (
            <div
              className="flex items-center border-2 border-solid border-border rounded-lg p-2 mb-2"
              key={index}>
              <div className="flex items-center gap-2 truncate flex-1">
                <div
                  className={cn(
                    'text-text min-w-4 min-h-4',
                    deviceIcons.find((icon) => icon.type === device.platform)?.icon ||
                      'i-tabler:device-desktop'
                  )}></div>
                <div className="flex flex-col line-height-1em">
                  <p className="truncate font-bold text-(3.5 text) break-all">
                    {ip === device.ip ? (
                      <span className="text-pri mr-1 font-900">[{t('common.you')}]</span>
                    ) : (
                      ''
                    )}
                    <span>{device.uname}</span>
                  </p>
                  <span className="text-(3 text2) break-all">{device.address}</span>
                </div>
              </div>
              <div className="flex items-center pl-2 gap-2">
                {ip !== device.ip && selectedFiles.length > 0 && (
                  <div
                    className="cursor-pointer rd-full duration-300 bg-pri/20 w-6 h-6 flex items-center justify-center hover:(bg-pri/30) active:(scale-95)"
                    onClick={() => handleSendToDevice(device)}
                    title={t('discover.sendFiles')}>
                    <div className="i-tabler:send text-pri text-3"></div>
                  </div>
                )}
                <div
                  className="cursor-pointer rd-full duration-300 bg-border/60 w-6 h-6 flex items-center justify-center hover:(bg-pri/30) active:(scale-95)"
                  onClick={() => {
                    BrowserOpenURL(`http://${device.address}/download/page`)
                  }}>
                  <div className="i-tabler:square-rounded-arrow-up text-text text-3"></div>
                </div>
              </div>
            </div>
          ))}
        </div>
      </main>

      {showSendDialog && selectedDevice && (
        <div className="fixed inset-0 bg-black/50 flex items-center justify-center z-50">
          <div className="bg-bg rounded-lg p-4 w-80 max-w-[90vw]">
            <h3 className="font-bold text-(5 text) mb-3">
              {t('discover.sendTo')} {selectedDevice.uname}
            </h3>
            <div className="mb-4 max-h-40 overflow-auto">
              {selectedFiles.map((file, idx) => (
                <div key={idx} className="flex items-center justify-between py-1 text-(3.5 text2)">
                  <span className="truncate">{file.Name}</span>
                  <span>{calcFileSize(file.Size)}</span>
                </div>
              ))}
            </div>
            <div className="flex items-center justify-end gap-2">
              <Button
                variant="outline"
                size="sm"
                onClick={() => {
                  setShowSendDialog(false)
                  setSelectedDevice(null)
                }}>
                {t('common.cancel')}
              </Button>
              <Button size="sm" variant="destructive" onClick={confirmSend} disabled={isSending}>
                {isSending ? t('discover.sending') : t('common.send')}
              </Button>
            </div>
          </div>
        </div>
      )}
    </div>
  )
}

export default Discover
