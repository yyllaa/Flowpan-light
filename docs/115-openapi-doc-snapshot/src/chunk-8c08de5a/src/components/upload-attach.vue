//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//
//

import DialogBox from './dialogBox.vue';
const lodash = window._;


export const getFileNameExt = (filename) => {
    let fileName = filename.lastIndexOf(".");
    let fileNameLength = filename.length;
    return filename.substring(fileName + 1, fileNameLength).toUpperCase();
}

export default {
    components: {
        DialogBox
    },
    props: {
        dialogMode: {
            default: false,
        },
        slotComponent: {
            default: 'div',
        },
        limit: {
            default: 1,
        },
        limitSize: {
            default: 5 * 1024 * 1024,
        },
        typeLimit: {
            type: Array,
            default() {
                return ['JPG', 'JPEG', 'PNG']
            },
        },
        accept: {
            type: String,
            default: '*',
        },
        typeErrTip: {
            type: String,
            default: '格式错误',
        },
        loadTip: {
            type: String,
            default: '上传中',
        },
        errTip: {
            type: String,
            default: '上传失败',
        },
        uploadTarget: {
            type: String,
            default: 'U_3_-12',
        },
        ossApi: {
            default: 'default'
        }
    },
    computed: {
        multiple(){
            return this.limit > 1;
        },
    },
    data() {
        return {
            pendingList: [],
            successList: [],
        }
    },
    mounted() {},
    methods: {
        startUpload() {
            if (this.pendingList.length) {
                top.$.alertTip('还有文件上传中，请稍等');
                return;
            }
            let div = document.createElement('div');
            div.style.position='absolute';
            div.style.left=0;
            div.style.top=0;
            div.style.width=0;
            div.style.height=0;
            div.style.overflow='hidden';

            document.body.appendChild(div);
            div.innerHTML = `<form action=""><input style="font-size:999px" accept="${this.accept}" type="file" ${this.multiple ? 'multiple="multiple"' : ''} /></form>`;

            let form = div.childNodes[0];
            let input = form.childNodes[0];
            if ( this.$refs.dialog) {
                this.$refs.dialog.close();
            }
            const vm = this;
            $(input).off('change').on('change',function(e){
                let files = this.files;
                const filesList = Array.from(files);
                if(files.length){
                    if(files.length > (vm.limit || 1)){
                        top.$.alertTip('文件个数不能超过'+(vm.limit || 1)+'个');
                        return false;
                    }
                    const tooLarge = !filesList.reduce((ans, item) => {
                        if(item['size']*1 > vm.limitSize) {
                            top.$.alertTip('文件不能大于'+Util.File.ShowSize(vm.limitSize,0));
                            return false;
                        }
                        return ans && true;
                    }, true)
                    if (tooLarge) return;

                    if (vm.typeLimit) {
                        const typeErr = !filesList.reduce((ans, item) => {
                            const diff = getFileNameExt(item.name);
                            if (vm.typeLimit.indexOf(diff) == -1) {
                                return false
                            }
                            return ans && true;
                        }, true)
                        if (typeErr) {
                            top.$.alertTip(vm.typeErrTip);
                            return false;
                        }
                    }
                    if (vm.loadTip) $.loadTip(vm.loadTip)
                    filesList.forEach(item => {
                        vm.pendingList.push(item.name);
                    })
                    vm.successList = [];
                    const removePending = (name) => {
                        const idx = vm.pendingList.findIndex(item => item == name)
                        if (idx > -1){
                            vm.pendingList.splice(idx, 1);
                        }
                    }
                    oofUtil.ossUpload.uploadByFile(files,{
                        api: vm.ossApi == 'images' ? '//uplb.115.com/3.0/imginitupload.php' : undefined,
                        params: function (file) {
                            return {
                                userid: window.USER_ID,
                                filename: file.name,
                                filesize: file.size,
                                target: vm.uploadTarget,
                            }
                        },
                        target: vm.uploadTarget,
                        uploadSuccess:function (f,data) {
                            removePending(f.name);
                            if(data.state){
                                vm.uploadCallback(data, () => {
                                    removePending(lodash.get(data, 'data.file_id'));
                                })
                            }else{
                                $.alertTip(vm.errTip);
                            }
                            if (!vm.pendingList.length) {
                                document.body.removeChild(div);
                            }
                        },
                        uploadError:function (f,data) {
                            removePending(f.name);
                            $.alertTip(vm.errTip);
                            if (!vm.pendingList.length) {
                                document.body.removeChild(div);
                            }
                        }
                    });
                } else {
                    try {
                        $.alertTip('请选择文件');
                    } catch (e) {
                    }
                }
                form.reset();
            })
            input.click();
        },
        show(){
            if (this.pendingList.length) {
                top.$.alertTip('还有文件上传中，请稍等');
                return;
            }
            this.$refs.dialog.show();
        },
        uploadCallback(data, cb){
            const file = this.ossApi === 'images' ? lodash.pick(data, ['data', 'img_info']) : lodash.get(data, 'data', {})
            if(this.ossApi === 'default' && !file.ico) {
                file.ico = /.+?\..+?/.test(file.file_name) ? file.file_name.replace(/^.*?\.([\w\d]+)$/, "$1").toLocaleLowerCase() : '';
            }

            cb && cb(true);
            this.successList.push(file);
            if (this.pendingList.length > 0) {
                this.$emit('process', file, this.pendingList.length);
            } else {
                $.closeTip();
                this.$emit('process', file, this.pendingList.length);  // 这里再多触发一次，告知进度
                this.$emit('success', this.successList);
            }
        },
        // 选择115文件
        selectFrom115: function(){
            if (this.pendingList.length) {
                top.$.alertTip('还有文件上传中，请稍等');
                return;
            }
            this.$refs.dialog.close();
            const _this = this;
            const vm = this;
            top.window.Core.FileSelectDG.Open(function(data){
                if(!data.length) {
                    return false;
                }
                if(data[0]['file_size']*1 > _this.limitSize) {
                    top.$.alertTip('文件不能大于'+Util.File.ShowSize(_this.limitSize,0));
                    return false;
                }
                let diff = getFileNameExt(data[0].file_name);
                if (_this.typeLimit.indexOf(diff) == -1) {
                    top.$.alertTip('格式错误');
                    return false;
                }
                data.forEach(item => {
                    vm.pendingList.push(item.file_id);
                })
                vm.successList = [];
                const removePending = (file_id) => {
                    const idx = vm.pendingList.findIndex(item => item == file_id)
                    if (idx > -1){
                        vm.pendingList.splice(idx, 1);
                    }
                }
                data.forEach(item => {
                    _this.uploadCallback({ data: item }, () => {
                        removePending(item.file_id);
                    })
                })
            }, {select:this.multiple ? 0 : 1, select_one: this.multiple ? 0 : 1});
            return false;
        },
    }
}
